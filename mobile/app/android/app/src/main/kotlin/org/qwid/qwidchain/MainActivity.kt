package org.qwid.qwidchain

import android.os.Handler
import android.os.Looper
import android.system.Os
import android.view.WindowManager
import io.flutter.embedding.android.FlutterFragmentActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodCall
import io.flutter.plugin.common.MethodChannel
import java.util.concurrent.Executors
import org.qwid.core.qwidmobile.Network
import org.qwid.core.qwidmobile.Qwidmobile
import org.qwid.core.qwidmobile.SignedTx
import org.qwid.core.qwidmobile.Wallet

/**
 * Hosts the Flutter UI and the Go wallet core (qwidmobile.aar) behind the
 * method channel "qwidchain/core". Keys live only in the Go core's memory;
 * nothing secret is logged here. A FragmentActivity because the biometric
 * prompt (local_auth) needs one.
 */
class MainActivity : FlutterFragmentActivity() {
    private val worker = Executors.newSingleThreadExecutor()
    private val main = Handler(Looper.getMainLooper())
    private var network: Network? = null
    private var wallet: Wallet? = null
    private var networkSchemes: Pair<String, String> = Pair("", "")

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        // The Go core's liboqs binding logs under $HOME/.qwid/logs if it ever
        // logs: give it the app's private directory before the library loads.
        try {
            Os.setenv("HOME", filesDir.absolutePath, true)
        } catch (_: Exception) {
        }
        // The phrase vault runs on the main thread: its lock check is a prompt.
        val vault = PhraseVault(this)
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, "qwidchain/vault").setMethodCallHandler { call, result ->
            fun <T> answer(r: Result<T>, value: (T) -> Any?) {
                r.fold({ result.success(value(it)) }, { e -> result.error((e as? VaultException)?.code ?: "vault_fault", null, null) })
            }
            try {
                when (call.method) {
                    "state" -> result.success(vault.state())
                    "seal" -> vault.seal(call.argument<ByteArray>("phrase")!!, call.argument<String>("reason") ?: "") { r -> answer(r) { null } }
                    "open" -> vault.open(call.argument<String>("reason") ?: "") { r -> answer(r) { it } }
                    "clear" -> { vault.clear(); result.success(null) }
                    "keyInfo" -> result.success(vault.keyInfo())
                    else -> result.notImplemented()
                }
            } catch (e: Exception) {
                result.error("vault_fault", null, null)
            }
        }
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, "qwidchain/core").setMethodCallHandler { call, result ->
            if (call.method == "setSecure") {
                val on = call.arguments as Boolean
                if (on) window.addFlags(WindowManager.LayoutParams.FLAG_SECURE)
                else window.clearFlags(WindowManager.LayoutParams.FLAG_SECURE)
                result.success(null)
            } else {
                worker.execute {
                    try {
                        val v = handle(call)
                        main.post { result.success(v) }
                    } catch (e: Exception) {
                        // The core's errors read "<code>: <detail>".
                        val msg = e.message ?: "internal: no message"
                        val code = msg.substringBefore(": ", "internal")
                        main.post { result.error(code, msg.substringAfter(": ", msg), null) }
                    }
                }
            }
        }
    }

    private fun tx(t: SignedTx): Map<String, Any> =
        mapOf("bytes" to t.bytes(), "hash" to t.txHash(), "fee" to t.fee(), "gas" to t.gas(), "height" to t.height(), "contract" to t.contract())

    private fun long(call: MethodCall, name: String): Long = (call.argument<Number>(name))!!.toLong()

    private fun handle(call: MethodCall): Any? {
        return when (call.method) {
            "selfTest" -> { Qwidmobile.selfTest(); null }
            "setNetwork" -> {
                val n = Qwidmobile.newNetwork(
                    call.argument<String>("chainTag"), long(call, "chainId"),
                    call.argument<String>("primary"), call.argument<String>("secondary"),
                    call.argument<Boolean>("primaryPaused")!!, long(call, "maxGasPrice"))
                wallet?.close(); wallet = null
                network = n
                networkSchemes = Pair(call.argument<String>("primary")!!, call.argument<String>("secondary")!!)
                n.maxGasPrice()
            }
            "newPhrase" -> Qwidmobile.newPhrase()
            "wordsWithPrefix" -> Qwidmobile.wordsWithPrefix(call.arguments as String, 6)
            "checkPhrase" -> { Qwidmobile.checkPhrase(call.arguments as ByteArray); null }
            "openWallet" -> {
                val phrase = call.argument<ByteArray>("phrase")!!
                try {
                    val net = network ?: throw Exception("network_invalid: no network set")
                    val w = Qwidmobile.openIdentity(net, phrase,
                        call.argument<String>("identityPrimary") ?: "", call.argument<String>("identitySecondary") ?: "")
                    wallet?.close()
                    wallet = w
                    val ids = w.keyIDs().split(",")
                    val cur = w.currentKeyIDs().split(",")
                    val schemes = w.identitySchemes().split(",")
                    mapOf("address" to w.address(), "primaryKeyId" to ids[0], "secondaryKeyId" to ids[1],
                        "currentPrimaryKeyId" to cur[0], "currentSecondaryKeyId" to cur[1],
                        "primaryScheme" to schemes[0], "secondaryScheme" to schemes[1],
                        "networkPrimary" to networkSchemes.first, "networkSecondary" to networkSchemes.second)
                } finally {
                    phrase.fill(0)
                }
            }
            "findIdentitySchemes" -> {
                val phrase = call.argument<ByteArray>("phrase")!!
                try {
                    Qwidmobile.findIdentitySchemes(phrase, call.argument<String>("primaryKeyId"), call.argument<String>("secondaryKeyId"))
                } finally {
                    phrase.fill(0)
                }
            }
            "buildRegisterSpare", "buildRegisterVouched" -> {
                val w = wallet ?: throw Exception("wallet_closed: no wallet")
                val slot = call.argument<Boolean>("slotPrimary")!!
                val p = long(call, "gasPrice"); val h = long(call, "height")
                val t = long(call, "sendingTime"); val x = long(call, "nonce")
                tx(if (call.method == "buildRegisterSpare") w.buildRegisterSpare(slot, p, h, t, x)
                   else w.buildRegisterVouched(slot, p, h, t, x))
            }
            "registrationFee" -> (network ?: throw Exception("network_invalid: no network set")).registrationFee(
                call.argument<String>("identityPrimary") ?: "", call.argument<String>("identitySecondary") ?: "",
                call.argument<Boolean>("vouched")!!, call.argument<Boolean>("slotPrimary")!!, long(call, "gasPrice"))
            "buildTransfer" -> tx((wallet ?: throw Exception("wallet_closed: no wallet")).buildTransfer(
                call.argument<String>("to"), long(call, "amount"), long(call, "gasPrice"),
                long(call, "height"), long(call, "sendingTime"), long(call, "nonce")))
            "buildOpening" -> tx((wallet ?: throw Exception("wallet_closed: no wallet")).buildOpening(
                long(call, "gasPrice"), long(call, "height"), long(call, "sendingTime"), long(call, "nonce")))
            "buildOpeningWithoutRecovery" -> tx((wallet ?: throw Exception("wallet_closed: no wallet")).buildOpeningWithoutRecovery(
                long(call, "gasPrice"), long(call, "height"), long(call, "sendingTime"), long(call, "nonce")))
            "buildStake", "buildUnstake", "buildWithdraw" -> {
                val w = wallet ?: throw Exception("wallet_closed: no wallet")
                val n = long(call, "account")
                val a = long(call, "amount"); val p = long(call, "gasPrice"); val h = long(call, "height")
                val t = long(call, "sendingTime"); val x = long(call, "nonce")
                tx(when (call.method) {
                    "buildStake" -> w.buildStake(n, a, p, h, t, x)
                    "buildUnstake" -> w.buildUnstake(n, a, p, h, t, x)
                    else -> w.buildWithdraw(n, a, p, h, t, x)
                })
            }
            "buildDeploy" -> tx((wallet ?: throw Exception("wallet_closed: no wallet")).buildDeploy(
                call.argument<String>("data"), long(call, "amount"), long(call, "gas"), long(call, "gasPrice"),
                long(call, "height"), long(call, "sendingTime"), long(call, "nonce")))
            "buildContractCall" -> tx((wallet ?: throw Exception("wallet_closed: no wallet")).buildContractCall(
                call.argument<String>("to"), call.argument<String>("data"), long(call, "amount"), long(call, "gas"),
                long(call, "gasPrice"), long(call, "height"), long(call, "sendingTime"), long(call, "nonce")))
            "contractGas" -> {
                val deploy = call.argument<Boolean>("deploy")!!
                val data = call.argument<String>("data")
                mapOf("min" to Qwidmobile.contractMinGas(deploy, data),
                    "estimate" to Qwidmobile.contractGasEstimate(deploy, data), "max" to Qwidmobile.contractMaxGas())
            }
            "encodeCall" -> Qwidmobile.encodeCall(call.argument<String>("function"), call.argument<String>("arguments"))
            "encodeDeploy" -> Qwidmobile.encodeDeploy(
                call.argument<String>("code"), call.argument<String>("types"), call.argument<String>("arguments"))
            "decodeResult" -> Qwidmobile.decodeResult(call.argument<String>("function"), call.argument<String>("output"))
            "openingFee" -> (wallet ?: throw Exception("wallet_closed: no wallet")).openingFee((call.arguments as Number).toLong())
            "transferFee" -> Qwidmobile.transferFee((call.arguments as Number).toLong())
            "closeWallet" -> { wallet?.close(); wallet = null; null }
            "parseAmount" -> Qwidmobile.parseAmount(call.arguments as String)
            "validRecipient" -> Qwidmobile.validRecipient(call.argument<String>("to"), call.argument<String>("from"))
            // Address text (qwd2…): every conversion is the Go core's.
            "addressText" -> Qwidmobile.addressText(call.arguments as String)
            "keyIdText" -> Qwidmobile.keyIdText(call.arguments as String)
            "parseAddress" -> Qwidmobile.parseAddress(call.arguments as String)
            else -> throw Exception("internal: unknown method ${call.method}")
        }
    }

    override fun onDestroy() {
        wallet?.close()
        wallet = null
        super.onDestroy()
    }
}
