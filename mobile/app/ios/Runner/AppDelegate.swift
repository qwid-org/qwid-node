import Flutter
import LocalAuthentication
import Qwidmobile
import Security
import UIKit

// The iOS host of the QWIDChain wallet: the same two method channels as the
// Android host (MainActivity.kt, PhraseVault.kt).
//
//   qwidchain/core   the Go wallet core (Qwidmobile.xcframework, built by
//                    mobile/build/bind-ios.sh). Keys live only in its memory.
//   qwidchain/vault  the recovery phrase in the Keychain, behind the device's
//                    lock check.
//
// docs/mobile-wallet.md, "iOS".

@main
@objc class AppDelegate: FlutterAppDelegate, FlutterImplicitEngineDelegate {
  private let core = CoreChannel()
  private let vault = PhraseVault()
  private let cover = PrivacyCover()

  override func application(
    _ application: UIApplication,
    didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?
  ) -> Bool {
    return super.application(application, didFinishLaunchingWithOptions: launchOptions)
  }

  override func applicationWillTerminate(_ application: UIApplication) {
    core.close()  // as Android's onDestroy: the keys are wiped
    super.applicationWillTerminate(application)
  }

  func didInitializeImplicitFlutterEngine(_ engineBridge: FlutterImplicitEngineBridge) {
    GeneratedPluginRegistrant.register(with: engineBridge.pluginRegistry)
    let messenger = engineBridge.applicationRegistrar.messenger()
    let core = self.core, vault = self.vault, cover = self.cover
    FlutterMethodChannel(name: "qwidchain/core", binaryMessenger: messenger)
      .setMethodCallHandler { call, result in
        if call.method == "setSecure" {
          cover.set(call.arguments as? Bool ?? false)
          result(nil)
        } else {
          core.handle(call, result)
        }
      }
    FlutterMethodChannel(name: "qwidchain/vault", binaryMessenger: messenger)
      .setMethodCallHandler { call, result in vault.handle(call, result) }
  }
}

// MARK: - qwidchain/core

/// An error the Dart side reads as PlatformException(code, detail).
private struct ChannelError: Error {
  let code: String
  let detail: String
}

/// The Go core behind "qwidchain/core". Every call runs on one serial queue,
/// as on Android: the core's wallet is not made for concurrent use.
private final class CoreChannel {
  private let queue = DispatchQueue(label: "org.qwid.qwidchain.core")
  private var network: QwidmobileNetwork?
  private var wallet: QwidmobileWallet?
  private var schemes = ("", "")

  init() {
    // As Android's Os.setenv("HOME", filesDir): the core's logger writes
    // under $HOME/.qwid/logs, and the container's root is not writable. The
    // core is linked in and its runtime copied the environment at launch,
    // so the core sets its own HOME.
    let dir = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
    if let dir = dir {
      var err: NSError?
      _ = QwidmobileSetHome(dir.path, &err)
    }
  }

  func close() {
    queue.sync {
      wallet?.close()
      wallet = nil
    }
  }

  func handle(_ call: FlutterMethodCall, _ result: @escaping FlutterResult) {
    queue.async {
      let answer: Any?
      do {
        answer = try self.run(call)
      } catch let e as ChannelError {
        answer = FlutterError(code: e.code, message: e.detail, details: nil)
      } catch {
        // The core's errors read "<code>: <detail>".
        let msg = (error as NSError).localizedDescription
        if let r = msg.range(of: ": ") {
          answer = FlutterError(
            code: String(msg[..<r.lowerBound]), message: String(msg[r.upperBound...]), details: nil)
        } else {
          answer = FlutterError(code: "internal", message: msg, details: nil)
        }
      }
      DispatchQueue.main.async { result(answer) }
    }
  }

  // Arguments, as the Dart side sends them (lib/core/qwid_core.dart).
  private func args(_ call: FlutterMethodCall) throws -> [String: Any] {
    guard let m = call.arguments as? [String: Any] else {
      throw ChannelError(code: "internal", detail: "\(call.method): no arguments")
    }
    return m
  }
  private func int(_ m: [String: Any], _ name: String) throws -> Int64 {
    guard let n = m[name] as? NSNumber else {
      throw ChannelError(code: "internal", detail: "missing \(name)")
    }
    return n.int64Value
  }
  private func flag(_ m: [String: Any], _ name: String) throws -> Bool {
    guard let n = m[name] as? NSNumber else {
      throw ChannelError(code: "internal", detail: "missing \(name)")
    }
    return n.boolValue
  }
  private func text(_ m: [String: Any], _ name: String) -> String { m[name] as? String ?? "" }
  private func bytes(_ m: [String: Any], _ name: String) throws -> Data {
    guard let d = m[name] as? FlutterStandardTypedData else {
      throw ChannelError(code: "internal", detail: "missing \(name)")
    }
    return d.data
  }

  /// Runs f with a copy of the phrase and overwrites the copy afterwards, as
  /// Android's phrase.fill(0).
  private func withPhrase<T>(_ phrase: Data, _ f: (Data) throws -> T) rethrows -> T {
    var copy = Data(phrase)
    defer { copy.resetBytes(in: 0..<copy.count) }
    return try f(copy)
  }

  private func open() throws -> QwidmobileWallet {
    guard let w = wallet else { throw ChannelError(code: "wallet_closed", detail: "no wallet") }
    return w
  }
  private func net() throws -> QwidmobileNetwork {
    guard let n = network else { throw ChannelError(code: "network_invalid", detail: "no network set") }
    return n
  }

  private func tx(_ t: QwidmobileSignedTx) -> [String: Any] {
    return [
      "bytes": FlutterStandardTypedData(bytes: t.bytes() ?? Data()),
      "hash": t.txHash(),
      "fee": NSNumber(value: t.fee()),
      "gas": NSNumber(value: t.gas()),
      "height": NSNumber(value: t.height()),
      "contract": t.contract(),
    ]
  }

  /// A Go function that reports through NSError**: throws what it reported.
  private func checked<T>(_ f: (NSErrorPointer) -> T) throws -> T {
    var err: NSError?
    let v = f(&err)
    if let err = err { throw err }
    return v
  }

  private func run(_ call: FlutterMethodCall) throws -> Any? {
    switch call.method {
    case "selfTest":
      _ = try checked { QwidmobileSelfTest($0) }
      return nil
    case "setNetwork":
      let m = try args(call)
      let chainId = try int(m, "chainId"), maxGas = try int(m, "maxGasPrice")
      let paused = try flag(m, "primaryPaused")
      let n = try checked {
        QwidmobileNewNetwork(
          text(m, "chainTag"), chainId, text(m, "primary"), text(m, "secondary"), paused, maxGas, $0)
      }
      guard let made = n else { throw ChannelError(code: "network_invalid", detail: "no network") }
      wallet?.close()
      wallet = nil
      network = made
      schemes = (text(m, "primary"), text(m, "secondary"))
      return NSNumber(value: made.maxGasPrice())
    case "newPhrase":
      guard let p = try checked({ QwidmobileNewPhrase($0) }) else {
        throw ChannelError(code: "internal", detail: "no phrase")
      }
      return FlutterStandardTypedData(bytes: p)
    case "wordsWithPrefix":
      return QwidmobileWordsWithPrefix(call.arguments as? String ?? "", 6)
    case "checkPhrase":
      guard let p = call.arguments as? FlutterStandardTypedData else {
        throw ChannelError(code: "internal", detail: "checkPhrase: no phrase")
      }
      _ = try withPhrase(p.data) { phrase in try checked { QwidmobileCheckPhrase(phrase, $0) } }
      return nil
    case "openWallet":
      let m = try args(call)
      let n = try net()
      let opened = try withPhrase(try bytes(m, "phrase")) { phrase in
        try checked {
          QwidmobileOpenIdentity(n, phrase, text(m, "identityPrimary"), text(m, "identitySecondary"), $0)
        }
      }
      guard let w = opened else { throw ChannelError(code: "internal", detail: "no wallet") }
      wallet?.close()
      wallet = w
      let ids = w.keyIDs().components(separatedBy: ",")
      let cur = w.currentKeyIDs().components(separatedBy: ",")
      let made = w.identitySchemes().components(separatedBy: ",")
      guard ids.count == 2, cur.count == 2, made.count == 2 else {
        throw ChannelError(code: "internal", detail: "unexpected key list")
      }
      return [
        "address": w.address(), "primaryKeyId": ids[0], "secondaryKeyId": ids[1],
        "currentPrimaryKeyId": cur[0], "currentSecondaryKeyId": cur[1],
        "primaryScheme": made[0], "secondaryScheme": made[1],
        "networkPrimary": schemes.0, "networkSecondary": schemes.1,
      ]
    case "findIdentitySchemes":
      let m = try args(call)
      return try withPhrase(try bytes(m, "phrase")) { phrase in
        try checked {
          QwidmobileFindIdentitySchemes(phrase, text(m, "primaryKeyId"), text(m, "secondaryKeyId"), $0)
        }
      }
    case "buildRegisterSpare", "buildRegisterVouched":
      let m = try args(call)
      let w = try open()
      let slot = try flag(m, "slotPrimary")
      let p = try int(m, "gasPrice"), h = try int(m, "height")
      let t = try int(m, "sendingTime"), x = try int(m, "nonce")
      return tx(
        call.method == "buildRegisterSpare"
          ? try w.buildRegisterSpare(slot, gasPrice: p, height: h, sendingTime: t, nonce: x)
          : try w.buildRegisterVouched(slot, gasPrice: p, height: h, sendingTime: t, nonce: x))
    case "registrationFee":
      let m = try args(call)
      var fee: Int64 = 0
      try net().registrationFee(
        text(m, "identityPrimary"), identitySecondary: text(m, "identitySecondary"),
        vouched: try flag(m, "vouched"), slotPrimary: try flag(m, "slotPrimary"),
        gasPrice: try int(m, "gasPrice"), ret0_: &fee)
      return NSNumber(value: fee)
    case "buildTransfer":
      let m = try args(call)
      return tx(
        try open().buildTransfer(
          text(m, "to"), amount: try int(m, "amount"), gasPrice: try int(m, "gasPrice"),
          height: try int(m, "height"), sendingTime: try int(m, "sendingTime"), nonce: try int(m, "nonce")))
    case "buildOpening":
      let m = try args(call)
      return tx(
        try open().buildOpening(
          try int(m, "gasPrice"), height: try int(m, "height"),
          sendingTime: try int(m, "sendingTime"), nonce: try int(m, "nonce")))
    case "buildOpeningWithoutRecovery":
      let m = try args(call)
      return tx(
        try open().buildOpeningWithoutRecovery(
          try int(m, "gasPrice"), height: try int(m, "height"),
          sendingTime: try int(m, "sendingTime"), nonce: try int(m, "nonce")))
    case "buildStake", "buildUnstake", "buildWithdraw":
      let m = try args(call)
      let w = try open()
      let n = Int(try int(m, "account"))
      let a = try int(m, "amount"), p = try int(m, "gasPrice"), h = try int(m, "height")
      let t = try int(m, "sendingTime"), x = try int(m, "nonce")
      switch call.method {
      case "buildStake":
        return tx(try w.buildStake(n, amount: a, gasPrice: p, height: h, sendingTime: t, nonce: x))
      case "buildUnstake":
        return tx(try w.buildUnstake(n, amount: a, gasPrice: p, height: h, sendingTime: t, nonce: x))
      default:
        return tx(try w.buildWithdraw(n, amount: a, gasPrice: p, height: h, sendingTime: t, nonce: x))
      }
    case "buildDeploy":
      let m = try args(call)
      return tx(
        try open().buildDeploy(
          text(m, "data"), amount: try int(m, "amount"), gas: try int(m, "gas"),
          gasPrice: try int(m, "gasPrice"), height: try int(m, "height"),
          sendingTime: try int(m, "sendingTime"), nonce: try int(m, "nonce")))
    case "buildContractCall":
      let m = try args(call)
      return tx(
        try open().buildContractCall(
          text(m, "to"), dataHex: text(m, "data"), amount: try int(m, "amount"), gas: try int(m, "gas"),
          gasPrice: try int(m, "gasPrice"), height: try int(m, "height"),
          sendingTime: try int(m, "sendingTime"), nonce: try int(m, "nonce")))
    case "contractGas":
      let m = try args(call)
      let deploy = try flag(m, "deploy")
      var least: Int64 = 0
      var estimate: Int64 = 0
      _ = try checked { QwidmobileContractMinGas(deploy, text(m, "data"), &least, $0) }
      _ = try checked { QwidmobileContractGasEstimate(deploy, text(m, "data"), &estimate, $0) }
      return [
        "min": NSNumber(value: least), "estimate": NSNumber(value: estimate),
        "max": NSNumber(value: QwidmobileContractMaxGas()),
      ]
    case "encodeCall":
      let m = try args(call)
      return try checked { QwidmobileEncodeCall(text(m, "function"), text(m, "arguments"), $0) }
    case "encodeDeploy":
      let m = try args(call)
      return try checked { QwidmobileEncodeDeploy(text(m, "code"), text(m, "types"), text(m, "arguments"), $0) }
    case "decodeResult":
      let m = try args(call)
      return try checked { QwidmobileDecodeResult(text(m, "function"), text(m, "output"), $0) }
    case "openingFee":
      return NSNumber(value: try open().openingFee((call.arguments as? NSNumber)?.int64Value ?? 0))
    case "transferFee":
      return NSNumber(value: QwidmobileTransferFee((call.arguments as? NSNumber)?.int64Value ?? 0))
    case "closeWallet":
      wallet?.close()
      wallet = nil
      return nil
    case "parseAmount":
      var units: Int64 = 0
      _ = try checked { QwidmobileParseAmount(call.arguments as? String ?? "", &units, $0) }
      return NSNumber(value: units)
    case "validRecipient":
      let m = try args(call)
      return QwidmobileValidRecipient(text(m, "to"), text(m, "from"))
    // Address text (qwd2…): every conversion is the Go core's.
    case "addressText":
      return try checked { QwidmobileAddressText(call.arguments as? String ?? "", $0) }
    case "keyIdText":
      return try checked { QwidmobileKeyIdText(call.arguments as? String ?? "", $0) }
    case "parseAddress":
      return try checked { QwidmobileParseAddress(call.arguments as? String ?? "", $0) }
    default:
      throw ChannelError(code: "internal", detail: "unknown method \(call.method)")
    }
  }
}

// MARK: - qwidchain/vault

/// The recovery phrase as one Keychain item that only this device holds and
/// that opens only after the device's lock check (Face ID, Touch ID or the
/// passcode), every time it is read. The counterpart of Android's
/// PhraseVault.kt:
///
///   - kSecAttrAccessibleWhenPasscodeSetThisDeviceOnly: in no backup, on no
///     other device; iOS deletes the item when the passcode is removed, which
///     the app reports as "lost" (the phrase has to be entered again).
///   - .userPresence: biometry or passcode. Enrolling a new face or finger
///     does not invalidate the item (the Android key is made the same way).
///
/// The Keychain outlives an uninstall and UserDefaults does not, so the first
/// launch of an install removes an item an earlier install left behind.
private final class PhraseVault {
  private let service = "org.qwid.qwidchain.phrase"
  private let account = "phrase.v2"
  private let installedKey = "qwidchain.vault.installed"
  private let sealedKey = "qwidchain.vault.sealed"
  private let defaults = UserDefaults.standard
  private let queue = DispatchQueue(label: "org.qwid.qwidchain.vault")

  init() {
    if !defaults.bool(forKey: installedKey) {
      SecItemDelete(base() as CFDictionary)
      defaults.set(false, forKey: sealedKey)
      defaults.set(true, forKey: installedKey)
    }
  }

  private func base() -> [String: Any] {
    return [
      kSecClass as String: kSecClassGenericPassword,
      kSecAttrService as String: service,
      kSecAttrAccount as String: account,
    ]
  }

  private func deviceSecure() -> Bool {
    return LAContext().canEvaluatePolicy(.deviceOwnerAuthentication, error: nil)
  }

  /// Whether the item exists, asked without any prompt: attributes need no
  /// lock check, the data does.
  private func exists() -> Bool {
    var q = base()
    q[kSecReturnAttributes as String] = true
    q[kSecMatchLimit as String] = kSecMatchLimitOne
    let silent = LAContext()
    silent.interactionNotAllowed = true
    q[kSecUseAuthenticationContext as String] = silent
    let st = SecItemCopyMatching(q as CFDictionary, nil)
    return st == errSecSuccess || st == errSecInteractionNotAllowed
  }

  private func state() -> String {
    if exists() { return "sealed" }
    return defaults.bool(forKey: sealedKey) ? "lost" : "empty"
  }

  private func reason(_ call: FlutterMethodCall) -> String {
    let r = (call.arguments as? [String: Any])?["reason"] as? String ?? ""
    // LAContext refuses an empty reason.
    return r.isEmpty ? "Confirm it is you" : r
  }

  private func fail(_ code: String) -> FlutterError {
    return FlutterError(code: code, message: nil, details: nil)
  }

  func handle(_ call: FlutterMethodCall, _ result: @escaping FlutterResult) {
    let done: (Any?) -> Void = { v in DispatchQueue.main.async { result(v) } }
    switch call.method {
    case "state":
      result(state())
    case "clear":
      SecItemDelete(base() as CFDictionary)
      defaults.set(false, forKey: sealedKey)
      result(nil)
    case "keyInfo":
      result([
        "exists": exists(), "authRequired": true, "validitySeconds": 0,
        "invalidatedByEnrollment": false, "perUse": true, "store": "keychain",
      ])
    case "seal":
      guard let phrase = ((call.arguments as? [String: Any])?["phrase"] as? FlutterStandardTypedData)?.data
      else { return result(fail("vault_fault")) }
      guard deviceSecure() else { return result(fail("no_device_lock")) }
      // As on Android, storing asks for the lock check too.
      let context = LAContext()
      context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason(call)) { ok, _ in
        guard ok else { return done(self.fail("not_authenticated")) }
        self.queue.async { done(self.store(phrase)) }
      }
    case "open":
      let why = reason(call)
      queue.async { done(self.read(why)) }
    default:
      result(FlutterMethodNotImplemented)
    }
  }

  /// Stores the phrase, replacing an earlier item. nil, or the error.
  private func store(_ phrase: Data) -> Any? {
    var cfError: Unmanaged<CFError>?
    guard
      let access = SecAccessControlCreateWithFlags(
        nil, kSecAttrAccessibleWhenPasscodeSetThisDeviceOnly, .userPresence, &cfError)
    else { return fail("vault_fault") }
    SecItemDelete(base() as CFDictionary)
    defaults.set(false, forKey: sealedKey)
    var q = base()
    q[kSecValueData as String] = phrase
    q[kSecAttrAccessControl as String] = access
    q[kSecAttrSynchronizable as String] = false
    let st = SecItemAdd(q as CFDictionary, nil)
    guard st == errSecSuccess else {
      return fail(st == errSecNotAvailable || st == errSecAuthFailed ? "no_device_lock" : "vault_fault")
    }
    defaults.set(true, forKey: sealedKey)
    return nil
  }

  /// Reads the phrase behind the system's lock check. The bytes, or the error.
  private func read(_ why: String) -> Any? {
    let context = LAContext()
    context.localizedReason = why
    var q = base()
    q[kSecReturnData as String] = true
    q[kSecMatchLimit as String] = kSecMatchLimitOne
    q[kSecUseAuthenticationContext as String] = context
    var out: CFTypeRef?
    let st = SecItemCopyMatching(q as CFDictionary, &out)
    switch st {
    case errSecSuccess:
      guard let d = out as? Data else { return fail("vault_fault") }
      return FlutterStandardTypedData(bytes: d)
    case errSecItemNotFound:
      // Nothing was ever stored, or iOS removed it with the passcode.
      return fail(defaults.bool(forKey: sealedKey) ? "phrase_lost" : "not_authenticated")
    case errSecUserCanceled, errSecAuthFailed, errSecInteractionNotAllowed:
      return fail("not_authenticated")
    default:
      return fail("vault_fault")
    }
  }
}

// MARK: - setSecure

/// What iOS offers in place of Android's FLAG_SECURE. While the Dart side has
/// asked for a secure screen (the recovery phrase is shown), the app's window
/// is covered whenever it is not in front - so the app switcher's snapshot
/// shows nothing - and while the screen is recorded or mirrored. iOS gives an
/// app no way to refuse a screenshot the user takes: that part of FLAG_SECURE
/// has no counterpart.
private final class PrivacyCover {
  private var on = false
  private var cover: UIView?

  init() {
    let nc = NotificationCenter.default
    nc.addObserver(
      forName: UIApplication.willResignActiveNotification, object: nil, queue: .main
    ) { [weak self] _ in self?.update(inFront: false) }
    nc.addObserver(
      forName: UIApplication.didBecomeActiveNotification, object: nil, queue: .main
    ) { [weak self] _ in self?.update(inFront: true) }
    nc.addObserver(
      forName: UIScreen.capturedDidChangeNotification, object: nil, queue: .main
    ) { [weak self] _ in self?.update(inFront: UIApplication.shared.applicationState == .active) }
  }

  func set(_ secure: Bool) {
    on = secure
    update(inFront: UIApplication.shared.applicationState == .active)
  }

  private func window() -> UIWindow? {
    let windows = UIApplication.shared.connectedScenes
      .compactMap { $0 as? UIWindowScene }
      .flatMap { $0.windows }
    return windows.first { $0.isKeyWindow } ?? windows.first
  }

  private func update(inFront: Bool) {
    let hide = on && (!inFront || UIScreen.main.isCaptured)
    if !hide {
      cover?.removeFromSuperview()
      cover = nil
      return
    }
    guard cover == nil, let w = window() else { return }
    let v = UIView(frame: w.bounds)
    v.autoresizingMask = [.flexibleWidth, .flexibleHeight]
    v.backgroundColor = UIColor(red: 0xEF / 255.0, green: 0xE6 / 255.0, blue: 0xD6 / 255.0, alpha: 1)
    w.addSubview(v)
    cover = v
  }
}
