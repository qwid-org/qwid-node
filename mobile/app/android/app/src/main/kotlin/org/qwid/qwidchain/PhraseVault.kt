package org.qwid.qwidchain

import android.app.KeyguardManager
import android.content.Context
import android.os.Build
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyInfo
import android.security.keystore.KeyPermanentlyInvalidatedException
import android.security.keystore.KeyProperties
import android.security.keystore.UserNotAuthenticatedException
import android.util.Base64
import androidx.biometric.BiometricManager.Authenticators
import androidx.biometric.BiometricPrompt
import androidx.core.content.ContextCompat
import androidx.fragment.app.FragmentActivity
import androidx.lifecycle.Lifecycle
import java.security.KeyStore
import javax.crypto.AEADBadTagException
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.SecretKeyFactory
import javax.crypto.spec.GCMParameterSpec

/** A failure the Dart side knows by its code. */
class VaultException(val code: String) : Exception(code)

/**
 * The recovery phrase, encrypted with AES-256-GCM under a key of the Android
 * Keystore that works only after the device's lock check:
 *  - Android 11+ (API 30): every use of the key needs its own check (biometric
 *    or the device PIN/pattern/password), bound to the operation through the
 *    prompt's CryptoObject;
 *  - Android 8-10: the key works for [WINDOW_SECONDS] after a check.
 * Enrolling a new fingerprint does not invalidate the key; removing the screen
 * lock destroys it (Android does), and the phrase is then entered again.
 * The key never leaves the keystore (StrongBox when the phone has one); the
 * ciphertext lies in the app's private preferences, which are in no backup
 * (allowBackup is off).
 */
class PhraseVault(private val activity: FragmentActivity) {
    private val perUse = Build.VERSION.SDK_INT >= Build.VERSION_CODES.R
    private val prefs get() = activity.getSharedPreferences("qwidchain_vault", Context.MODE_PRIVATE)
    private val store get() = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }

    private fun key(): SecretKey? = store.getKey(ALIAS, null) as SecretKey?

    private fun deviceSecure(): Boolean =
        (activity.getSystemService(Context.KEYGUARD_SERVICE) as KeyguardManager).isDeviceSecure

    private fun newKey(strongBox: Boolean): SecretKey {
        val b = KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
            .setKeySize(256)
            .setUserAuthenticationRequired(true)
            .setInvalidatedByBiometricEnrollment(false)
        if (perUse) {
            b.setUserAuthenticationParameters(0, KeyProperties.AUTH_BIOMETRIC_STRONG or KeyProperties.AUTH_DEVICE_CREDENTIAL)
        } else {
            @Suppress("DEPRECATION")
            b.setUserAuthenticationValidityDurationSeconds(WINDOW_SECONDS)
        }
        if (strongBox && Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) b.setIsStrongBoxBacked(true)
        val g = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
        g.init(b.build())
        return g.generateKey()
    }

    /** The key in the keystore if it can still be used, else a new one. */
    private fun usableKey(): SecretKey {
        key()?.let { k ->
            try {
                Cipher.getInstance(TRANSFORM).init(Cipher.ENCRYPT_MODE, k)
                return k
            } catch (_: KeyPermanentlyInvalidatedException) {
                store.deleteEntry(ALIAS)
            } catch (_: UserNotAuthenticatedException) {
                return k
            }
        }
        // A new key opens nothing sealed before: drop the old ciphertext with
        // the old key, so the vault reads "empty", never "sealed" with a
        // ciphertext that cannot be opened.
        prefs.edit().remove(IV).remove(CT).commit()
        val hasStrongBox = Build.VERSION.SDK_INT >= Build.VERSION_CODES.P &&
            activity.packageManager.hasSystemFeature("android.hardware.strongbox_keystore")
        if (hasStrongBox) {
            try {
                return newKey(true)
            } catch (_: Exception) {
                // StrongBoxUnavailableException, and whatever else a phone's
                // StrongBox throws: the ordinary keystore is the fallback.
            }
        }
        return newKey(false)
    }

    /** "empty", "sealed", or "lost": a ciphertext whose key is gone for good. */
    fun state(): String {
        val p = prefs
        if (!p.contains(CT)) return "empty"
        val k = key() ?: return "lost"
        return try {
            Cipher.getInstance(TRANSFORM).init(Cipher.DECRYPT_MODE, k, GCMParameterSpec(128, iv()))
            "sealed"
        } catch (_: KeyPermanentlyInvalidatedException) {
            "lost"
        } catch (_: Exception) {
            "sealed" // not authenticated yet: the key is there
        }
    }

    private fun iv(): ByteArray = Base64.decode(prefs.getString(IV, ""), Base64.NO_WRAP)

    /**
     * Asks for the lock check and hands [use] a cipher made by [init] that the
     * check authorised. [done] gets the result or a VaultException.
     */
    private fun <T> withCipher(reason: String, init: (Cipher) -> Unit, use: (Cipher) -> T, done: (Result<T>) -> Unit) {
        if (!deviceSecure()) return done(Result.failure(VaultException("no_device_lock")))
        // A prompt asked for while the activity is stopped never answers
        // (androidx.biometric drops it): refuse at once instead of hanging.
        if (!activity.lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED) || activity.supportFragmentManager.isStateSaved) {
            return done(Result.failure(VaultException("not_authenticated")))
        }
        val cipher = Cipher.getInstance(TRANSFORM)
        try {
            if (perUse) init(cipher)
        } catch (_: KeyPermanentlyInvalidatedException) {
            return done(Result.failure(VaultException("phrase_lost")))
        } catch (e: Exception) {
            return done(Result.failure(VaultException("vault_fault")))
        }
        val info = BiometricPrompt.PromptInfo.Builder()
            .setTitle(reason.ifEmpty { activity.applicationInfo.loadLabel(activity.packageManager).toString() })
            .setAllowedAuthenticators(
                (if (perUse) Authenticators.BIOMETRIC_STRONG else Authenticators.BIOMETRIC_WEAK) or Authenticators.DEVICE_CREDENTIAL)
            .build()
        val prompt = BiometricPrompt(activity, ContextCompat.getMainExecutor(activity), object : BiometricPrompt.AuthenticationCallback() {
            override fun onAuthenticationSucceeded(result: BiometricPrompt.AuthenticationResult) {
                done(try {
                    val c = if (perUse) (result.cryptoObject?.cipher ?: throw VaultException("vault_fault")) else cipher.also(init)
                    Result.success(use(c))
                } catch (_: KeyPermanentlyInvalidatedException) {
                    Result.failure(VaultException("phrase_lost"))
                } catch (_: AEADBadTagException) {
                    // The ciphertext is not of this key.
                    Result.failure(VaultException("phrase_lost"))
                } catch (_: UserNotAuthenticatedException) {
                    // Android 8-10: the check passed with something the
                    // keystore does not count (a weak biometric).
                    Result.failure(VaultException("not_authenticated"))
                } catch (e: VaultException) {
                    Result.failure(e)
                } catch (_: Exception) {
                    Result.failure(VaultException("vault_fault"))
                })
            }

            override fun onAuthenticationError(errorCode: Int, errString: CharSequence) {
                done(Result.failure(VaultException("not_authenticated")))
            }
        })
        try {
            if (perUse) prompt.authenticate(info, BiometricPrompt.CryptoObject(cipher)) else prompt.authenticate(info)
        } catch (_: Exception) {
            done(Result.failure(VaultException("not_authenticated")))
        }
    }

    /** Encrypts and stores [phrase]; the stored copy changes only on success. */
    fun seal(phrase: ByteArray, reason: String, done: (Result<Unit>) -> Unit) {
        val k = try {
            if (!deviceSecure()) throw VaultException("no_device_lock")
            usableKey()
        } catch (e: VaultException) {
            phrase.fill(0); return done(Result.failure(e))
        } catch (_: Exception) {
            phrase.fill(0); return done(Result.failure(VaultException("vault_fault")))
        }
        withCipher(reason, { it.init(Cipher.ENCRYPT_MODE, k) }, { c ->
            val ct = c.doFinal(phrase)
            val ok = prefs.edit()
                .putString(IV, Base64.encodeToString(c.iv, Base64.NO_WRAP))
                .putString(CT, Base64.encodeToString(ct, Base64.NO_WRAP))
                .commit()
            if (!ok) throw VaultException("vault_fault")
        }) { r -> phrase.fill(0); done(r) }
    }

    /** The stored phrase, after the lock check. */
    fun open(reason: String, done: (Result<ByteArray>) -> Unit) {
        if (!prefs.contains(CT)) return done(Result.failure(VaultException("not_authenticated")))
        val k = key() ?: return done(Result.failure(VaultException("phrase_lost")))
        val ct = Base64.decode(prefs.getString(CT, ""), Base64.NO_WRAP)
        val nonce = iv()
        withCipher(reason, { it.init(Cipher.DECRYPT_MODE, k, GCMParameterSpec(128, nonce)) }, { it.doFinal(ct) }, done)
    }

    fun clear() {
        prefs.edit().remove(IV).remove(CT).commit()
        try {
            store.deleteEntry(ALIAS)
        } catch (_: Exception) {
        }
    }

    /** What the keystore says about the key (for the device test). */
    fun keyInfo(): Map<String, Any?> {
        val k = key() ?: return mapOf("exists" to false)
        val i = SecretKeyFactory.getInstance(k.algorithm, "AndroidKeyStore").getKeySpec(k, KeyInfo::class.java) as KeyInfo
        @Suppress("DEPRECATION")
        return mapOf(
            "exists" to true,
            "authRequired" to i.isUserAuthenticationRequired,
            "validitySeconds" to i.userAuthenticationValidityDurationSeconds,
            "invalidatedByEnrollment" to i.isInvalidatedByBiometricEnrollment,
            "insideSecureHardware" to i.isInsideSecureHardware,
            "perUse" to perUse,
            "sdk" to Build.VERSION.SDK_INT,
        )
    }

    companion object {
        const val ALIAS = "qwidchain.phrase.v2"
        const val TRANSFORM = "AES/GCM/NoPadding"
        const val WINDOW_SECONDS = 5
        private const val IV = "iv"
        private const val CT = "ct"
    }
}
