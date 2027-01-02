import 'dart:async';
import 'dart:convert';
import 'dart:math';

import 'package:flutter/foundation.dart';

import '../api/api_client.dart';
import '../api/models.dart';
import '../api/network_guard.dart';
import '../core/qwid_core.dart';
import '../storage/app_store.dart';
import '../storage/secret_store.dart';
import 'elapsed.dart';
import 'height_guard.dart';
import 'pending_store.dart';
import 'send_planner.dart';
import 'send_tracker.dart';

/// Overwrites secret bytes where it can. Bytes that came over the platform
/// channel are a read-only view and cannot be overwritten from Dart.
void wipe(Uint8List? b) {
  if (b == null) return;
  try {
    b.fillRange(0, b.length, 0);
  } on UnsupportedError {
    // read-only view
  }
}

/// What the app is built from; tests pass fakes.
class Services {
  Services({
    required this.core,
    required this.secrets,
    required this.store,
    required this.apiFor,
    this.defaultApi = '',
    this.desktop = false,
    DateTime Function()? now,
    Random? random,
    this.pollInterval = const Duration(seconds: 5),
    this.openingWait = const Duration(minutes: 3),
    this.otherSchemes = const bool.fromEnvironment('QWID_OTHER_SCHEMES'),
  }) : now = now ?? DateTime.now,
       random = random ?? Random.secure();

  final QwidCore core;
  final SecretStore secrets;
  final AppStore store;

  /// Throws ApiException('insecure_address') for an address it may not use.
  final ApiClient Function(Uri base) apiFor;
  final String defaultApi;

  /// The program runs on Windows, macOS or Linux.
  final bool desktop;
  final DateTime Function() now;
  final Random random;

  /// How often an account's activation is looked for, and for how long.
  final Duration pollInterval;
  final Duration openingWait;

  /// A build for test networks: a wallet may be made there under schemes this
  /// release does not name.
  final bool otherSchemes;
}

enum Stage { starting, needsApi, blocked, noWallet, locked, ready }

/// A failure with a code the app has a text for (l10n/error_texts.dart).
/// [refusal] true: [code] is one of the API's refusal reasons.
class AppError implements Exception {
  const AppError(this.code, {this.refusal = false, this.detail = ''});
  final String code;

  /// With contract_refused: the contract's own words.
  final String detail;
  final bool refusal;
  @override
  String toString() => 'AppError($code)';
}

/// A deployment or a contract call as it will be signed.
class ContractTx {
  const ContractTx({
    required this.deploy,
    required this.data,
    required this.gas,
    this.function = '',
    this.arguments = '',
    this.tried = true,
    this.needed = 0,
  });
  final bool deploy;

  /// The initcode or the call data, hex digits.
  final String data;
  final int gas;

  /// As the user wrote them, for the review.
  final String function;
  final String arguments;

  /// The server ran it first and it went through; false: it could not run it,
  /// and unless the user named the gas, [gas] is a guess.
  final bool tried;

  /// The gas the trial asked for when the user named less, else 0.
  final int needed;
}

/// The gas price a node's own wallets sign at (keyactions.DefaultGasPrice).
const usualGasPrice = 10;

/// What a send would cost and whether it can be made. Signs nothing.
class Quote {
  const Quote({
    required this.to,
    this.toText = '',
    required this.amount,
    required this.gasPrice,
    required this.fee,
    required this.openingFee,
    this.recovery = true,
    required this.plan,
    this.kind,
    this.account,
    this.registration,
    this.contract,
  });

  /// The recipient as 40 hex digits; for a staking operation the delegated
  /// account's address.
  final String to;

  /// The recipient as people write it ("qwd2…"), for a transfer.
  final String toText;

  /// Null for a transfer; else the staking operation and its account.
  final StakeKind? kind;
  final int? account;

  /// Set for a key registration: the offer it carries out. Its recipient is
  /// the wallet itself and it moves nothing.
  final KeyOffer? registration;

  /// Set for a contract transaction; [to] is '' when it deploys.
  final ContractTx? contract;
  final int amount;
  final int gasPrice;
  final int fee;

  /// 0 unless the account is activated first.
  final int openingFee;

  /// The activation sets the wallet's recovery commitment.
  final bool recovery;
  final SendPlan plan;

  /// As the chain sees it: negative for an unstake and a withdrawal.
  int get signedAmount =>
      kind == StakeKind.unstake || kind == StakeKind.withdraw
      ? -amount
      : amount;

  /// What leaves the balance: a release pays its fees only.
  int get total => (signedAmount > 0 ? amount : 0) + fee + openingFee;
  bool get canSend => plan is Send || plan is OpenThenSend;

  /// Far above what a transaction usually costs: ten times the usual gas
  /// price, or more than 1 QWD. The price and a contract's gas may be the
  /// server's word.
  bool get highFee =>
      gasPrice > 10 * usualGasPrice || fee + openingFee > 100000000;
}

/// A wallet the phrase being restored gives, with what the chain holds.
class RestoreCandidate {
  const RestoreCandidate(this.wallet, this.balance, this.onChain);
  final WalletInfo wallet;
  final int balance;
  final bool onChain;
}

/// The program ends after this long at most, whatever the core still does.
const closeWait = Duration(seconds: 10);

/// A desktop's vault file without a wallet record: the settings were lost, or
/// the program ended between sealing the words and recording the wallet.
enum FoundVault { none, sealed, unreadable }

enum SendStep { activating, waitingActivation, sending }

/// The wallet's state and everything the screens ask of it.
///
/// The keys exist in memory only while a transaction is being signed: the
/// phrase is read from the device's secure store (behind its biometric or
/// passcode check), the Go core derives the keys, signs, and the wallet is
/// closed again.
class Session extends ChangeNotifier {
  Session(this.s);
  final Services s;

  Stage stage = Stage.starting;

  /// Why the app is blocked (a code of error_texts.dart).
  String blockCode = '';
  ApiClient? api;
  NetworkInfo? net;
  WalletInfo? wallet;
  AccountInfo? account;
  List<TxInfo> history = [];
  String historyNext = '';
  SendTracker? tracker;

  /// The last refresh's failure, '' when it worked.
  String refreshError = '';
  String apiAddress = '';

  // Address text. The app keeps addresses as 40 hex digits (the wallet
  // record, pending sends, comparisons) and shows them as text ("qwd2…"),
  // which only the Go core computes.
  final _addressTexts = <String, String>{};
  final _resolvingTexts = <String>{};
  static final _hex40 = RegExp(r'^[0-9a-f]{40}$');

  /// The text form of an address held as hex. Until the core has answered
  /// (the first frame) it is "0x" and the hex - also a form every address
  /// field takes - and listeners are told when the text is there.
  String textOf(String hex) {
    final known = _addressTexts[hex];
    if (known != null) return known;
    if (!_hex40.hasMatch(hex)) return hex;
    if (_resolvingTexts.add(hex)) {
      resolveText(hex).whenComplete(() => _resolvingTexts.remove(hex));
    }
    return '0x$hex';
  }

  /// [textOf], waited for.
  Future<String> resolveText(String hex) async {
    final known = _addressTexts[hex];
    if (known != null) return known;
    if (!_hex40.hasMatch(hex)) return hex;
    try {
      final t = await s.core.addressText(hex);
      final fresh = _addressTexts[hex] != t;
      _addressTexts[hex] = t;
      if (fresh && !_gone) notifyListeners();
      return t;
    } catch (_) {
      return '0x$hex';
    }
  }

  /// This wallet's address as people write it; '' without a wallet.
  String get addressText => wallet == null ? '' : textOf(wallet!.address);

  bool _gone = false;
  @override
  void dispose() {
    _gone = true;
    super.dispose();
  }

  void _set(Stage st, [String code = '']) {
    if (st != stage) _endRequests();
    stage = st;
    blockCode = code;
    notifyListeners();
  }

  String _code(Object e) => switch (e) {
    AppError(:final code) => code,
    CoreError(:final code) => code,
    ApiException(:final code) => code,
    OtherNetwork() => 'other_network',
    NotAuthenticated() => 'not_authenticated',
    NoDeviceLock() => 'no_device_lock',
    PhraseLost() => 'phrase_lost',
    VaultNewer() => 'vault_newer',
    _ => 'internal',
  };

  // Work that waits for the server or the user can outlive what it was begun
  // for. Each such act keeps the number it began with and stops when that is
  // no longer the current one.

  /// The current adoption of a wallet ([_restore], [chooseCandidate]).
  int _adoption = 0;

  /// The adoption that opened the core's wallet last; null when another act
  /// did. The core holds one wallet, and an adoption closes only its own.
  int? _openedBy;

  /// The current stretch of one [stage]. On a desktop nothing begun before
  /// it asks for a password: the wallet was locked or removed since.
  int _stretch = 0;

  void _endRequests() {
    _stretch++;
    if (s.secrets case final PasswordSecrets p) p.endRequests();
  }

  void _sameStretch(int at) {
    if (!s.desktop) return;
    if (at != _stretch || _closed != null) {
      throw const AppError('not_authenticated');
    }
  }

  /// Starts an adoption, which ends the one before it.
  int _beginAdoption() {
    _refuseSecondWallet();
    return ++_adoption;
  }

  void _sameAdoption(int mine) {
    if (mine != _adoption) throw const AppError('not_authenticated');
  }

  void _refuseSecondWallet() {
    if (wallet == null) return;
    throw AppError(s.desktop ? 'wallet_found' : 'wallet_exists');
  }

  /// The words can take the place of a forgotten password ([reenterPhrase]).
  bool get canForgetPassword => s.desktop && wallet != null;

  /// Set at the start; always none on a phone.
  FoundVault foundVault = FoundVault.none;

  Future<FoundVault> _findVault() async {
    if (!s.desktop || wallet != null) return FoundVault.none;
    if (await s.secrets.phraseLost()) return FoundVault.unreadable;
    return await s.secrets.hasPhrase() ? FoundVault.sealed : FoundVault.none;
  }

  /// [e] for the screens. A desktop whose vault went missing or bad since the
  /// start goes on to the words ([phraseLost]).
  AppError _secretsError(Object e) {
    if (e is PhraseLost && canForgetPassword) {
      phraseLost = true;
      notifyListeners();
    }
    return AppError(_code(e));
  }

  /// Self-test, server, network check - in that order, before anything can
  /// be signed. Any failure blocks the app with its reason.
  ///
  /// One at a time: a second one that began before the first had its tracker
  /// would leave that tracker writing over the records of its own.
  Future<void> boot() {
    _adoption++;
    final r = _booting.then((_) => _boot());
    _booting = r.catchError((_) {});
    return r;
  }

  Future<void> _booting = Future.value();

  Future<void> _boot() async {
    _set(Stage.starting);
    try {
      await s.core.selfTest();
    } catch (e) {
      final c = _code(e);
      return _set(
        Stage.blocked,
        c.startsWith('selftest_') ? c : 'selftest_vectors',
      );
    }
    try {
      apiAddress = (await s.store.get(keyApiBase)) ?? s.defaultApi;
      wallet = await loadWalletInfo(s.store);
      if (wallet != null) await resolveText(wallet!.address);
    } catch (_) {
      return _set(Stage.blocked, 'store_unreadable');
    }
    if (apiAddress.isEmpty) return _set(Stage.needsApi);
    try {
      api = s.apiFor(Uri.parse(apiAddress));
      net = await NetworkGuard(api!, s.store, now: s.now).check();
      await s.core.setNetwork(net!);
    } catch (e) {
      final c = _code(e);
      // No server to rely on now, and a wallet on this phone: open it without the
      // network (address, receive). Nothing can be signed until a later
      // network read passed the same checks ([_network]).
      if (wallet == null ||
          !const {
            'unreachable',
            'busy',
            'rate_limited',
            'node_unavailable',
            'height_ahead',
          }.contains(c)) {
        return _set(Stage.blocked, c);
      }
      net = null;
    }
    try {
      await tracker?.retire();
      tracker = wallet == null ? null : await _trackerOf(wallet!);
      _created =
          wallet != null &&
          await s.store.get('$keyCreated.${wallet!.address}') != null;
    } catch (_) {
      return _set(Stage.blocked, 'store_unreadable');
    }
    if (wallet != null) {
      // Also a wallet record with no stored phrase at all (a delete that was
      // interrupted, a sealing that never completed).
      try {
        phraseLost =
            await s.secrets.phraseLost() || !await s.secrets.hasPhrase();
      } catch (e) {
        // The desktop's file is of a newer version, or the system refuses to
        // read it: neither is a lost phrase.
        final c = _code(e);
        if (c == 'vault_newer' || c == 'vault_fault') {
          return _set(Stage.blocked, c);
        }
        phraseLost = false;
      }
    }
    try {
      foundVault = await _findVault();
    } catch (e) {
      // Never "no wallet": a new one would replace what is there.
      return _set(Stage.blocked, _code(e));
    }
    _set(wallet == null ? Stage.noWallet : Stage.locked);
  }

  /// The chain tag [w] is bound to, with its sends stored under it: called
  /// before the binding changes, so that they stay with their network. Not
  /// known: taken as the mainnet, which is judged the stricter.
  Future<String> _keepSends(WalletInfo w) async {
    final tag = await s.store.get(keyChainTag) ?? mainnetTag;
    await StoredPendingStore.migrate(s.store, w.address, tag);
    return tag;
  }

  /// The sends recorded for [w].
  Future<SendTracker> _trackerOf(WalletInfo w) async {
    final tag = await _keepSends(w);
    final t = SendTracker(
      api!,
      StoredPendingStore(s.store, w.address, tag),
      now: s.now,
      mainnet: tag == mainnetTag,
      tag: tag,
    );
    await t.load();
    return t;
  }

  /// Stores a server address after checking it may be used, then starts again.
  ///
  /// With [newNetwork] (the network was started anew, and the user said so
  /// on the address screen) a server of another network than the wallet is
  /// bound to is taken after the device's lock check, as [acceptNewNetwork]
  /// takes it: without it a phone with a bound wallet and no stored address
  /// had no way past the address screen.
  Future<void> setApiAddress(String text, {String? newNetwork}) async {
    final at = _stretch;
    final u = Uri.tryParse(text.trim());
    if (u == null) throw const AppError('insecure_address');
    // Stored only when it answers, and with the network the wallet is bound
    // to: a typo or another network's server must not lock the app out.
    var other = false;
    var tag = '';
    try {
      final n = await s.apiFor(u).network();
      final bound = await s.store.get(keyChainTag);
      other = bound != null && bound != n.chainTag;
      tag = n.chainTag;
      if (other && newNetwork == null) {
        throw const AppError('other_network');
      }
    } on AppError {
      rethrow;
    } catch (e) {
      throw AppError(_code(e));
    }
    if (other) {
      _sameStretch(at);
      try {
        await s.secrets.authenticate(newNetwork!);
      } catch (e) {
        throw AppError(_code(e));
      }
      await _bind(tag);
    }
    await s.store.set(keyApiBase, u.toString());
    await HeightGuard.forget(s.store);
    await boot();
  }

  /// After the network was started anew (a new genesis): binds the wallet to
  /// the network the server answers now, behind the device's lock check. The
  /// phrase and the address stay. What was sent on the old network stays with
  /// it: the same answer could come from a server that lies, and goes back to
  /// the old network next.
  Future<void> acceptNewNetwork(String reason) async {
    try {
      await s.secrets.authenticate(reason);
    } catch (e) {
      throw AppError(_code(e));
    }
    final String tag;
    try {
      tag = (await api!.network()).chainTag;
    } catch (e) {
      throw AppError(_code(e));
    }
    await _bind(tag);
    await boot();
  }

  /// Binds to [tag] at once: a wallet bound to no network could not say whose
  /// sends it has.
  Future<void> _bind(String tag) async {
    final w = wallet ?? await loadWalletInfo(s.store);
    if (w != null) await _keepSends(w);
    await s.store.set(keyChainTag, tag);
  }

  Future<String> newPhrase() async {
    final b = await s.core.newPhrase();
    final words = utf8.decode(b);
    wipe(b);
    return words;
  }

  /// Makes [words] this phone's wallet: checked, keys derived once for the
  /// address, the phrase stored in the device's secure store.
  /// Whether the app is on screen; the app's lifecycle observer sets it. A
  /// desktop's always counts as such: its sends go on in a minimised window.
  bool inFront = true;

  /// The phone's clock against the server's, at the last network read.
  Duration? _clockSkew;

  /// The phone's clock differs from the server's by more than a minute: a
  /// transaction is stamped with the phone's time, and the network refuses
  /// one stamped too far from its own.
  bool get clockOff =>
      (_clockSkew?.abs() ?? Duration.zero) > const Duration(seconds: 60);

  /// The phone's keystore destroyed the key that sealed the phrase (its
  /// screen lock was removed): the wallet is shown, nothing can be signed
  /// until the phrase is entered again ([reenterPhrase]).
  bool phraseLost = false;

  /// [at]: the [_stretch] the act began in.
  Future<Uint8List> _readPhrase(String reason, int at) async {
    _sameStretch(at);
    try {
      return await s.secrets.readPhrase(reason);
    } on PhraseLost {
      phraseLost = true;
      notifyListeners();
      throw const AppError('phrase_lost');
    }
  }

  static Uint8List _normal(String words) => Uint8List.fromList(
    utf8.encode(words.trim().toLowerCase().split(RegExp(r'\s+')).join(' ')),
  );

  /// Stores the phrase again for the wallet already on this phone. A phrase
  /// that does not give this wallet's keys is wallet_mismatch and nothing
  /// changes. On a desktop it also opens a locked wallet: whoever has the
  /// words and chose a new password needs no other check.
  Future<void> reenterPhrase(String words, {String reason = ''}) async {
    final phrase = _normal(words);
    final at = _stretch;
    final opens = canForgetPassword && stage == Stage.locked;
    try {
      if (!await s.secrets.deviceLockSet()) {
        throw const AppError('no_device_lock');
      }
      await s.core.checkPhrase(Uint8List.fromList(phrase));
      final n = await _network();
      _sameStretch(at);
      await _learnKeys(phrase, n);
      _sameStretch(at);
      await s.secrets.savePhrase(phrase, reason: reason);
      phraseLost = false;
    } on AppError {
      rethrow;
    } catch (e) {
      throw AppError(_code(e));
    } finally {
      wipe(phrase);
      await s.core.closeWallet().catchError((_) {});
    }
    if (opens && at == _stretch) {
      _set(Stage.ready);
      return refresh();
    }
    notifyListeners();
  }

  /// Makes the words of [foundVault] this computer's wallet, after their
  /// password. The file stays as it is.
  Future<void> openFoundVault(String reason) async {
    final mine = _beginAdoption();
    final Uint8List phrase;
    try {
      phrase = await s.secrets.readPhrase(reason);
    } catch (e) {
      if (e is PhraseLost) {
        foundVault = await _findVault().catchError((_) => foundVault);
        notifyListeners();
      }
      throw AppError(_code(e));
    }
    await _restore(phrase, reason, mine, sealed: true);
  }

  /// [reason] is shown by the lock check that seals the phrase.
  /// [created]: the words are new, made by [newPhrase].
  Future<void> adoptPhrase(
    String words, {
    String reason = '',
    bool created = false,
  }) async =>
      _restore(_normal(words), reason, _beginAdoption(), created: created);

  /// [sealed]: the phrase came from the store and is not written again.
  /// Overwrites [phrase].
  Future<void> _restore(
    Uint8List phrase,
    String reason,
    int mine, {
    bool sealed = false,
    bool created = false,
  }) async {
    try {
      if (!await s.secrets.deviceLockSet()) {
        throw const AppError('no_device_lock');
      }
      await s.core.checkPhrase(Uint8List.fromList(phrase));
      final found = await _candidatesOf(phrase, mine);
      _sameAdoption(mine);
      final onChain = [
        for (final c in found)
          if (c.onChain) c,
      ];
      if (onChain.length > 1) {
        // Neither is taken silently: the user chooses (chooseCandidate).
        cancelRestore();
        _restoring = Uint8List.fromList(phrase);
        _restoreReason = reason;
        _restoreSealed = sealed;
        candidates = onChain;
        notifyListeners();
        return;
      }
      // The one with something on chain; else a wallet of the network's
      // schemes, which is the first candidate.
      await _adopt(
        phrase,
        onChain.isEmpty ? found.first.wallet : onChain.first.wallet,
        reason,
        mine,
        sealed: sealed,
        created: created && onChain.isEmpty,
      );
    } on AppError {
      rethrow;
    } on CoreError catch (e) {
      throw AppError(e.code);
    } catch (e) {
      throw AppError(_code(e));
    } finally {
      wipe(phrase);
      if (_openedBy == mine) await s.core.closeWallet().catchError((_) {});
    }
    _sameAdoption(mine);
    _set(Stage.ready);
    await refresh();
  }

  /// The wallets a phrase being restored gives that have something on
  /// chain, when there is more than one; empty otherwise.
  List<RestoreCandidate> candidates = const [];
  Uint8List? _restoring;
  String _restoreReason = '';
  bool _restoreSealed = false;

  /// Restores candidate [i] of [candidates].
  Future<void> chooseCandidate(int i) async {
    final waiting = _restoring;
    if (waiting == null || i < 0 || i >= candidates.length) return;
    final w = candidates[i].wallet;
    final mine = _beginAdoption();
    // [cancelRestore] overwrites the one that waits.
    final phrase = Uint8List.fromList(waiting);
    try {
      await _adopt(phrase, w, _restoreReason, mine, sealed: _restoreSealed);
    } catch (e) {
      throw AppError(_code(e));
    } finally {
      wipe(phrase);
    }
    _sameAdoption(mine);
    cancelRestore();
    _set(Stage.ready);
    await refresh();
  }

  /// Forgets a restore that waits for the user's choice, or for what follows
  /// it.
  void cancelRestore() {
    wipe(_restoring);
    _restoring = null;
    if (candidates.isNotEmpty) {
      _adoption++;
      candidates = const [];
      notifyListeners();
    }
  }

  /// Set while an adoption's words are being sealed.
  Future<void>? _sealing;

  /// [mine]: the caller's [_adoption]. Nothing is stored once it has ended or
  /// there is a wallet.
  Future<void> _adopt(
    Uint8List phrase,
    WalletInfo w,
    String reason,
    int mine, {
    required bool sealed,
    bool created = false,
  }) async {
    if (!sealed) {
      // An ended adoption may still be sealing, and must not do so last.
      while (_sealing != null) {
        await _sealing;
      }
      // Looked at again, as recording the wallet may have failed after an
      // earlier sealing.
      final found = await _findVault();
      _sameAdoption(mine);
      _refuseSecondWallet();
      foundVault = found;
      if (found == FoundVault.sealed) {
        notifyListeners();
        throw const AppError('wallet_found');
      }
      final done = Completer<void>();
      _sealing = done.future;
      try {
        await s.secrets.savePhrase(phrase, reason: reason);
      } finally {
        _sealing = null;
        done.complete();
      }
    }
    final SendTracker sends;
    try {
      // Before the wallet is recorded: whatever fails here can be tried again.
      sends = await _trackerOf(w);
      await resolveText(w.address);
      _sameAdoption(mine);
      _refuseSecondWallet();
      await s.store.set('$keyCreated.${w.address}', created ? '1' : null);
      final on = await s.store.get(keyChainTag);
      await sends.forgetFinalOpenings();
      await s.store.set('$keyOpened.${w.address}.$on', null);
      _sameAdoption(mine);
      _refuseSecondWallet();
      await saveWalletInfo(s.store, w);
      _sameAdoption(mine);
    } catch (_) {
      // The words are sealed and no wallet is recorded for them.
      foundVault = await _findVault().catchError((_) => foundVault);
      notifyListeners();
      rethrow;
    }
    phraseLost = false;
    foundVault = FoundVault.none;
    wallet = w;
    tracker = sends;
    _created = created;
  }

  /// This app made the wallet and has not seen its account open: the
  /// recovery commitment the wallet knows, its first, is the right one. An
  /// account that is open may have a later one, which an activation must not
  /// replace - and that it is not open is the server's word.
  bool _created = false;

  /// Whether the account was seen open on [n]. An open account never closes,
  /// and an activation of it would drop a recovery commitment that has not
  /// taken force yet: none is signed there again. Restoring the wallet
  /// forgets it. Its own final activation counts before a round marked it.
  Future<bool> _wasOpen(WalletInfo w, NetworkInfo n) async {
    final t = tracker;
    return t != null && t.tag == n.chainTag && t.hasFinalOpening ||
        await s.store.get('$keyOpened.${w.address}.${n.chainTag}') != null;
  }

  /// Once [keys] say the account is open, the wallet is as a restored one.
  Future<void> _seenOpen(WalletInfo w, NetworkInfo n, KeyState? keys) async {
    if (keys == null || keys.unopened) return;
    await _markOpen(w, n);
  }

  /// One round over the sends. An activation of this wallet that became final
  /// opened the account, whatever is said of its keys. Asked every round, as
  /// the app may have stopped before it was marked; restoring the wallet
  /// forgets the record with the mark.
  Future<void> _tick(NetworkInfo n) async {
    final t = tracker!, w = wallet!;
    await t.tick(_height(n));
    if (t.hasFinalOpening) await _markOpen(w, n);
  }

  Future<void> _markOpen(WalletInfo w, NetworkInfo n) async {
    final key = '$keyOpened.${w.address}.${n.chainTag}';
    if (await s.store.get(key) == null) await s.store.set(key, '1');
    if (await s.store.get('$keyCreated.${w.address}') != null) {
      await s.store.set('$keyCreated.${w.address}', null);
    }
    // The answer may be a deleted wallet's.
    if (wallet?.address == w.address) _created = false;
  }

  /// The identities the phrase may be, each with what the chain holds for
  /// it. On a network of the default schemes there is one and the chain is
  /// not asked. A state that cannot be read restores nothing
  /// (keys_unavailable): a guess could hide the wallet that holds the coins.
  Future<List<RestoreCandidate>> _candidatesOf(
    Uint8List phrase,
    int mine,
  ) async {
    final n = await _network();
    _sameAdoption(mine);
    if (!knownSchemes(n, others: s.otherSchemes)) throw const AppError('schemes_unknown');
    await s.core.setNetwork(n);
    final pairs = identityCandidates(n);
    final out = <RestoreCandidate>[];
    for (final (p, sec) in pairs) {
      _sameAdoption(mine);
      _openedBy = mine;
      final w = await s.core.openWallet(
        Uint8List.fromList(phrase),
        identityPrimary: p,
        identitySecondary: sec,
      );
      if (pairs.length == 1) {
        out.add(RestoreCandidate(w, 0, false));
        break;
      }
      final keys = await api!.keys(
        w.address,
        w.keyIdsFor(n.primary.name, n.secondary.name),
      );
      if (keys == null) throw const AppError('keys_unavailable');
      final balance = (await api!.account(w.address)).balance;
      out.add(
        RestoreCandidate(
          w,
          balance,
          !keys.unopened || keys.hasCommitments || balance > 0,
        ),
      );
    }
    return out;
  }

  Future<void> unlock(String reason) async {
    try {
      await s.secrets.authenticate(reason);
    } catch (e) {
      throw _secretsError(e);
    }
    _set(Stage.ready);
    await refresh();
  }

  /// A new password for the desktop's vault, after the current one.
  Future<void> changePassword(String reason) async {
    try {
      await (s.secrets as PasswordSecrets).changePassword(reason);
    } catch (e) {
      throw _secretsError(e);
    }
  }

  void lock() {
    // A send in progress finishes first: its keys close when it ends.
    if (stage != Stage.ready || sending) return;
    s.core.closeWallet().catchError((_) {});
    _set(Stage.locked);
  }

  /// Ends what the user began and left, a wallet being created or restored
  /// and every password asked for, without an open wallet to lock.
  void abandon() {
    _adoption++;
    _endRequests();
    cancelRestore();
  }

  Future<void>? _closed;

  /// Before the program ends: nothing more is begun, what the vault's file is
  /// doing is finished, and the core forgets the keys. Never fails, and takes
  /// [closeWait] at most.
  Future<void> close() =>
      _closed ??= _close().timeout(closeWait).then((_) {}, onError: (_) {});

  Future<void> _close() async {
    _endRequests();
    if (s.secrets case PasswordSecrets(:final working)) {
      final idle = Completer<void>();
      void look() {
        if (!working.value && !idle.isCompleted) idle.complete();
      }

      working.addListener(look);
      look();
      await idle.future;
      working.removeListener(look);
    }
    await s.core.closeWallet();
  }

  /// The balance less what unresolved sends may still take.
  int get available {
    var v = account?.balance ?? 0;
    for (final p in tracker?.sends ?? const <PendingSend>[]) {
      if (p.unresolved) v -= p.spend;
    }
    return v < 0 ? 0 : v;
  }

  int _bound = 0;

  /// The server's height, as far as it is believed.
  int _height(NetworkInfo n) => n.nodeHeight > _bound ? _bound : n.nodeHeight;

  /// The height to stamp into a transaction. Nothing is signed at one that is
  /// too far ahead for the time that passed ([HeightGuard]).
  int _stamp(NetworkInfo n) {
    if (n.nodeHeight > _bound) throw const AppError('height_ahead');
    return n.nodeHeight;
  }

  Future<NetworkInfo> _network() async {
    final n = await NetworkGuard(api!, s.store, now: s.now).check();
    // After a start without a server the core has no network yet.
    if (net == null) await s.core.setNetwork(n);
    net = n;
    _bound = await HeightGuard(s.store, s.now).bound(n);
    // Opened before the wallet was bound to a network: that one's sends.
    if (tracker != null && tracker!.tag != n.chainTag) {
      final old = tracker!;
      final tag = await s.store.get(keyChainTag);
      if (tag != old.tag) {
        await old.retire();
        final t = await _trackerOf(wallet!);
        if (identical(tracker, old)) tracker = t;
      }
    }
    final at = n.serverTime;
    _clockSkew = at == null ? null : s.now().difference(at);
    return n;
  }

  /// Balance, history and the pending sends, once. An answer that comes after
  /// the wallet or the server was changed is dropped.
  Future<void> refresh() async {
    final w = wallet, a = api;
    if (w == null || a == null) return;
    bool late() => wallet?.address != w.address || !identical(api, a);
    try {
      final n = await _network();
      if (late()) return;
      await _tick(n);
      if (late()) return;
      final acct = await a.account(w.address);
      if (late()) return;
      account = acct;
      await _readKeys(n);
      if (late()) return;
      final page = await a.history(w.address);
      if (late()) return;
      history = page.transactions;
      historyNext = page.next;
      refreshError = '';
    } on OtherNetwork {
      if (late()) return;
      return _set(Stage.blocked, 'other_network');
    } catch (e) {
      if (late()) return;
      refreshError = _code(e);
    }
    notifyListeners();
  }

  Future<void> loadMoreHistory() async {
    if (historyNext.isEmpty || wallet == null) return;
    try {
      final page = await api!.history(wallet!.address, cursor: historyNext);
      history = [...history, ...page.transactions];
      historyNext = page.next;
      refreshError = '';
    } catch (e) {
      refreshError = _code(e);
    }
    notifyListeners();
  }

  /// The activation's fee, from the live scheme (as the core computes it:
  /// 30,000 gas and 100 per byte of the key as it travels - 4 bytes of
  /// length, the scheme's name, the key (protocol 3G-1) - and of its 40
  /// bytes of data, 20 without the recovery commitment). [send] refuses to
  /// post an opening whose real fee differs.
  static int openingFeeFor(
    NetworkInfo n,
    int gasPrice, {
    bool recovery = true,
  }) {
    final live = n.primary.paused ? n.secondary : n.primary;
    final named = 4 + utf8.encode(live.name).length + live.publicKeyBytes;
    return (30000 + 100 * (named + (recovery ? 40 : 20))) * gasPrice;
  }

  Future<SendPlan> _plan(
    NetworkInfo n,
    String to,
    int amount,
    int fee,
    int openingFee, {
    bool ignoreOpening = false,
    StakeKind? kind,
    int? stakeAccount,
    bool contract = false,
  }) async {
    final w = wallet!;
    if (contract) {
      if (tracker!.blocksContract(to)) {
        return const CannotSend('contract_pending');
      }
    } else if (kind != null) {
      if (tracker!.blocksStakeOp(kind, stakeAccount!)) {
        return const CannotSend('stake_pending');
      }
    } else if (tracker!.blocksNewSendTo(to, amount)) {
      return const CannotSend('unresolved_same');
    }
    final acct = await api!.account(w.address);
    account = acct;
    final keys = await api!.keys(
      w.address,
      w.keyIdsFor(n.primary.name, n.secondary.name),
    );
    await _seenOpen(w, n, keys);
    if (keys != null && keys.unopened && await _wasOpen(w, n)) {
      // Our own activation, and a node that is a block behind or a fork.
      if (tracker!.openingUnderway) return const TryAgain('opening_pending');
      throw const AppError('was_open');
    }
    final spendable = AccountInfo(
      address: acct.address,
      balance: available,
      height: acct.height,
      hasPolicy: acct.hasPolicy,
    );
    // One in a block still counts while the server says "unopened".
    final openingPending =
        !ignoreOpening &&
        (tracker!.pendingOpening != null ||
            (keys?.unopened ?? false) && tracker!.openingUnderway);
    if (kind != null) {
      final st = await api!.staking(w.address);
      staking = st;
      return planStakeOp(
        net: n,
        kind: kind,
        amount: amount,
        fee: fee,
        openingFee: openingFee,
        acct: spendable,
        keys: keys,
        wallet: w,
        position: st.position(stakeAccount!),
        staking: st,
        nextHeight: n.nodeHeight + 1,
        openingPending: openingPending,
      );
    }
    return planSend(
      net: n,
      acct: spendable,
      keys: keys,
      wallet: w,
      amount: amount,
      fee: fee,
      openingFee: openingFee,
      openingPending: openingPending,
    );
  }

  /// The wallet's staking positions and the list of delegated accounts, as
  /// last read; null before the first read.
  StakingInfo? staking;
  ValidatorList? validators;
  String stakingError = '';

  /// Reads positions and validators. A failure keeps what was read before
  /// and names the error.
  Future<void> refreshStaking() async {
    final w = wallet, a = api;
    if (w == null || a == null) return;
    bool late() => wallet?.address != w.address || !identical(api, a);
    try {
      await _network();
      final positions = await a.staking(w.address);
      final all = await a.validators();
      if (late()) return;
      staking = positions;
      validators = all;
      stakingError = '';
    } on OtherNetwork {
      if (late()) return;
      return _set(Stage.blocked, 'other_network');
    } catch (e) {
      if (late()) return;
      stakingError = _code(e);
    }
    notifyListeners();
  }

  /// What a stake into, an unstake from or a reward withdrawal from
  /// delegated account [stakeAccount] costs and whether it can be made.
  /// Signs nothing.
  /// The gas price to sign at: the network's default for an empty text,
  /// otherwise a whole number from 1 to the network's maximum.
  static int gasPriceFor(NetworkInfo n, String text) {
    text = text.trim();
    if (text.isEmpty) return n.defaultGasPrice;
    if (!RegExp(r'^[0-9]{1,9}$').hasMatch(text)) {
      throw const AppError('gas_price_range');
    }
    final gp = int.parse(text);
    if (gp < 1 || (n.maxGasPrice > 0 && gp > n.maxGasPrice)) {
      throw const AppError('gas_price_range');
    }
    return gp;
  }

  Future<Quote> quoteStakeOp(
    StakeKind kind,
    int stakeAccount,
    String amountText, {
    String gasPriceText = '',
  }) async {
    if (stakeAccount < 1 || stakeAccount > 255) {
      throw const AppError('stake_account_range');
    }
    try {
      final amount = await s.core.parseAmount(amountText.trim());
      if (amount <= 0) throw const AppError('amount_range');
      final n = await _network();
      final gp = gasPriceFor(n, gasPriceText);
      final fee = await s.core.transferFee(gp);
      final recovery = _created;
      final opening = openingFeeFor(n, gp, recovery: recovery);
      final to = delegatedAddress(
        kind == StakeKind.withdraw ? stakeAccount + 256 : stakeAccount,
      );
      final plan = await _plan(
        n,
        to,
        amount,
        fee,
        opening,
        kind: kind,
        stakeAccount: stakeAccount,
      );
      notifyListeners();
      return Quote(
        to: to,
        amount: amount,
        gasPrice: gp,
        fee: fee,
        openingFee: plan is OpenThenSend ? opening : 0,
        recovery: recovery,
        plan: plan,
        kind: kind,
        account: stakeAccount,
      );
    } on AppError {
      rethrow;
    } catch (e) {
      throw AppError(_code(e));
    }
  }

  /// Signs and sends the staking operation [q] quoted; as [send].
  Future<PendingSend> sendStakeOp(
    Quote q,
    String reason, {
    void Function(SendStep)? onStep,
    Set<String> confirmed = const {},
  }) => send(q, reason, onStep: onStep, confirmed: confirmed);

  /// Checks the recipient and amount and says what the send costs.
  /// Throws [AppError] for input the core refuses or a server that cannot
  /// be read.
  Future<Quote> quote(
    String to,
    String amountText, {
    String gasPriceText = '',
  }) async {
    final w = wallet!;
    try {
      // What the person typed, pasted or scanned: the core reads it
      // ("qwd2…", in capitals too, or 0x and hex) and says why not.
      final refusal = await s.core.validRecipient(to, w.address);
      if (refusal.isNotEmpty) throw AppError(refusal);
      to = await s.core.parseAddress(to);
      final toText = await resolveText(to);
      final amount = await s.core.parseAmount(amountText.trim());
      if (amount <= 0) throw const AppError('amount_range');
      final n = await _network();
      final gp = gasPriceFor(n, gasPriceText);
      final fee = await s.core.transferFee(gp);
      final recovery = _created;
      final opening = openingFeeFor(n, gp, recovery: recovery);
      final plan = await _plan(n, to, amount, fee, opening);
      return Quote(
        to: to,
        toText: toText,
        amount: amount,
        gasPrice: gp,
        fee: fee,
        openingFee: plan is OpenThenSend ? opening : 0,
        recovery: recovery,
        plan: plan,
      );
    } on AppError {
      rethrow;
    } catch (e) {
      throw AppError(_code(e));
    }
  }

  Future<String> _contractAddress(String typed) async {
    final refusal = await s.core.validRecipient(typed, wallet!.address);
    if (refusal.isNotEmpty) throw AppError(refusal);
    return s.core.parseAddress(typed);
  }

  /// [ask], again a few times while the server is busy with another contract
  /// or a block.
  Future<ContractAnswer> _askContract(
    Future<ContractAnswer> Function() ask,
  ) async {
    for (var i = 0; ; i++) {
      try {
        final a = await ask();
        if (!a.ok) throw AppError('contract_refused', detail: a.reason);
        return a;
      } on ApiException catch (e) {
        if (e.code != 'busy' || e.status != 503 || i == 5) rethrow;
      }
      await Future<void>.delayed(const Duration(seconds: 1));
    }
  }

  /// What [function] of a contract answers now, without a transaction: the
  /// values when the signature says how to read them ('' else, or when they do
  /// not match it) and the returned data as hex digits.
  Future<({String values, String data})> readContract(
    String contract,
    String function,
    String arguments,
  ) async {
    try {
      final to = await _contractAddress(contract);
      final data = await s.core.encodeCall(function, arguments);
      await _network();
      final a = await _askContract(() => api!.readContract(to, data));
      var values = '';
      try {
        values = await s.core.decodeResult(function, a.output);
      } on CoreError catch (e) {
        if (e.code != 'contract_result') rethrow;
      }
      return (values: values, data: a.output);
    } on AppError {
      rethrow;
    } catch (e) {
      // An older server answers 404 with another code.
      if (e is ApiException && e.status == 404) {
        throw const AppError('disabled');
      }
      throw AppError(_code(e));
    }
  }

  /// What a call of [contract] costs, or with null the deployment of
  /// [function] as bytecode with its constructor's [types]. The server tries it
  /// first: one that would fail is refused here, for nothing, with the
  /// contract's reason. Signs nothing.
  Future<Quote> quoteContract({
    required String? contract,
    required String function,
    String types = '',
    String arguments = '',
    String amountText = '',
    String gasPriceText = '',
    String gasText = '',
  }) async {
    final w = wallet!;
    try {
      final deploy = contract == null;
      final to = deploy ? '' : await _contractAddress(contract);
      final toText = deploy ? '' : await resolveText(to);
      final data = deploy
          ? await s.core.encodeDeploy(function, types, arguments)
          : await s.core.encodeCall(function, arguments);
      final amount = amountText.trim().isEmpty
          ? 0
          : await s.core.parseAmount(amountText.trim());
      if (amount < 0) throw const AppError('amount_range');
      final bounds = await s.core.contractGas(deploy: deploy, data: data);
      if (bounds.min > bounds.max) throw const AppError('contract_data');
      gasText = gasText.trim();
      final typed = gasText.isEmpty
          ? null
          : RegExp(r'^[0-9]{1,9}$').hasMatch(gasText)
          ? int.parse(gasText)
          : -1;
      if (typed != null && (typed < bounds.min || typed > bounds.max)) {
        throw const AppError('gas_range');
      }
      final n = await _network();
      final gp = gasPriceFor(n, gasPriceText);
      final recovery = _created;
      final opening = openingFeeFor(n, gp, recovery: recovery);
      // What the account's state rules out is said before anything is tried.
      var plan = await _plan(
        n,
        to,
        amount,
        (typed ?? bounds.min) * gp,
        opening,
        contract: true,
      );
      if (plan is CannotSend) throw AppError(plan.reason);
      if (plan is TryAgain) throw AppError(plan.reason);
      var gas = typed ?? bounds.estimate;
      var tried = true;
      var needed = 0;
      try {
        final a = await _askContract(
          () => api!.simulate(
            from: w.address,
            to: deploy ? null : to,
            amount: amount,
            data: data,
          ),
        );
        if (typed == null) {
          gas = a.gas;
        } else if (typed < a.gas) {
          needed = a.gas;
        }
      } on ApiException catch (e) {
        // A server that does not run contracts, ran out of time or stays busy.
        final passing =
            e.status == 503 && (e.code == 'too_slow' || e.code == 'busy');
        if (e.status != 404 && !passing) rethrow;
        tried = false;
      }
      if (gas < bounds.min || gas > bounds.max) {
        throw const AppError('bad_answer');
      }
      final fee = gas * gp;
      final openingFee = plan is OpenThenSend ? opening : 0;
      if (amount + fee + openingFee > available) {
        plan = const CannotSend('insufficient');
      }
      notifyListeners();
      return Quote(
        to: to,
        toText: toText,
        amount: amount,
        gasPrice: gp,
        fee: fee,
        openingFee: openingFee,
        recovery: recovery,
        plan: plan,
        contract: ContractTx(
          deploy: deploy,
          data: data,
          gas: gas,
          function: (deploy ? types : function).trim(),
          arguments: arguments.trimRight(),
          tried: tried,
          needed: needed,
        ),
      );
    } on AppError {
      rethrow;
    } catch (e) {
      throw AppError(_code(e));
    }
  }

  int _nonce() => (s.random.nextInt(1 << 31) << 32) | s.random.nextInt(1 << 32);
  int _unix() => s.now().millisecondsSinceEpoch ~/ 1000;

  static String? _kindOf(Quote q) => switch (q) {
    Quote(registration: OfferNewKey()) => 'register_key',
    Quote(registration: _?) => 'register_spare',
    Quote(:final contract?) => contract.deploy ? 'deploy' : 'call',
    _ => q.kind?.name,
  };

  /// What [q] may repeat: earlier transactions that did not go through, says
  /// the server, and may still (see [SendTracker.earlier]).
  List<PendingSend> earlierOf(Quote q) => [
    ...?tracker?.earlier(to: q.to, kind: _kindOf(q)),
    if (q.openingFee > 0)
      ...?tracker?.earlier(to: q.to, isOpening: true),
  ];

  /// Whether sending [p] again does what [q] would, or activates its account.
  /// Not one a block already carried out as failed.
  static bool canResend(PendingSend p, Quote q) =>
      (p.state == SendState.refused || p.state == SendState.expired) &&
      (p.isOpening
          // The one the review shows: with a recovery commitment or without.
          ? p.recovery == q.recovery && p.fee == q.openingFee
          : p.kind == _kindOf(q) &&
              p.account == q.account &&
              p.amount == q.signedAmount &&
              p.data == (q.contract?.data ?? ''));

  /// Sends the bytes of [p] once more. Nothing is signed.
  Future<void> resend(PendingSend p) async {
    if (_sending) throw const AppError('send_in_progress');
    _sending = true;
    try {
      final n = await _network();
      if (p.isOpening && await _wasOpen(wallet!, n)) {
        throw const AppError('was_open');
      }
      final rec = await tracker!.resend(p.hash);
      if (rec.state == SendState.refused) {
        throw AppError(rec.reason ?? 'refused', refusal: true);
      }
    } on AppError {
      rethrow;
    } on OtherNetwork {
      _set(Stage.blocked, 'other_network');
      throw const AppError('other_network');
    } on DuplicateSend {
      throw const AppError('unresolved_same');
    } catch (e) {
      throw AppError(_code(e));
    } finally {
      _sending = false;
      notifyListeners();
    }
  }

  /// Signs and sends what [q] quoted, after the device's lock check. For an
  /// unopened account: the activation first, then - once the chain shows
  /// the key in force - the transfer. Returns the transfer's record.
  /// [confirmed]: the hashes of [earlierOf] the user agreed to sign beside.
  Future<PendingSend> send(
    Quote q,
    String reason, {
    void Function(SendStep)? onStep,
    Set<String> confirmed = const {},
  }) async {
    if (!q.canSend) throw AppError((q.plan as dynamic).reason as String);
    // One send at a time: a second one, started while the first waits for an
    // activation or for the lock check, could sign the same payment again.
    if (_sending) throw const AppError('send_in_progress');
    // Said before the keys are touched; the tracker decides, and tells one on
    // its way that is the very same from one that is not.
    if (earlierOf(q).any(
      (p) => !p.unresolved && !confirmed.contains(p.hash),
    )) {
      throw const AppError('repeat_unconfirmed');
    }
    _sending = true;
    try {
      return q.registration != null
          ? await _sendRegistration(q, reason, confirmed)
          : await _send(q, reason, onStep, confirmed);
    } finally {
      _sending = false;
    }
  }

  bool _sending = false;

  /// The send waits for its password.
  bool _asking = false;

  /// A send is being signed or waits for its account's activation. On a
  /// desktop one that still waits for the password does not count: a lock
  /// ends it, and nothing is signed.
  bool get sending => _sending && !(s.desktop && _asking);

  Future<Uint8List> _readPhraseToSend(String reason, int at) async {
    _asking = true;
    try {
      return await _readPhrase(reason, at);
    } finally {
      _asking = false;
    }
  }

  Future<PendingSend> _send(
    Quote q,
    String reason,
    void Function(SendStep)? onStep,
    Set<String> confirmed,
  ) async {
    final at = _stretch;
    final w = wallet!;
    Uint8List? phrase;
    try {
      // Decide again on fresh state before the keys are touched.
      var n = await _network();
      var plan = await _plan(
        n,
        q.to,
        q.amount,
        q.fee,
        openingFeeFor(n, q.gasPrice, recovery: q.recovery),
        kind: q.kind,
        stakeAccount: q.account,
        contract: q.contract != null,
      );
      if (plan is CannotSend) throw AppError(plan.reason);
      if (plan is TryAgain) throw AppError(plan.reason);
      _stamp(n);
      if (plan is OpenThenSend && q.openingFee == 0) {
        throw const AppError('fee_changed');
      }

      phrase = await _readPhraseToSend(reason, at);
      // The plan above was made for the key ids the record gave; if this
      // phrase read learned others (a scheme was replaced), plan again.
      final planned = w.currentIds(n.primary.name, n.secondary.name);
      final learned = await _learnKeys(phrase, n);
      if (!_same(
        planned,
        learned.currentIds(n.primary.name, n.secondary.name),
      )) {
        throw const AppError('scheme_changed');
      }

      if (plan is OpenThenSend) {
        // Judged here, not above: another read may have seen the account open
        // while the user was asked for the lock.
        if (await _wasOpen(w, n)) throw const AppError('was_open');
        if (q.recovery && !_created) throw const AppError('fee_changed');
        onStep?.call(SendStep.activating);
        final o = await s.core.buildOpening(
          gasPrice: q.gasPrice,
          height: _stamp(n),
          sendingTime: _unix(),
          nonce: _nonce(),
          recovery: q.recovery,
        );
        if (o.fee != q.openingFee) throw const AppError('fee_changed');
        final rec = await tracker!.start(
          bytes: o.bytes,
          hash: o.hash,
          height: o.height,
          amount: 0,
          fee: o.fee,
          to: w.address,
          isOpening: true,
          recovery: q.recovery,
          confirmed: confirmed,
        );
        notifyListeners();
        if (rec.state == SendState.refused) {
          throw AppError(rec.reason ?? 'refused', refusal: true);
        }
        onStep?.call(SendStep.waitingActivation);
        final until = s.now().add(s.openingWait);
        final waited = Elapsed(s.now);
        bool over() =>
            s.desktop ? waited.time >= s.openingWait : !s.now().isBefore(until);
        while (true) {
          await Future<void>.delayed(s.pollInterval);
          // Not in front: ask nothing and sign nothing until the user is
          // back (the transfer would otherwise be signed unseen).
          // Away past the wait: end it, so the keys do not stay in memory
          // and no payment is signed when the user comes back much later.
          if (!inFront) {
            if (over()) throw const AppError('opening_pending');
            continue;
          }
          n = await _network();
          await _tick(n);
          if (rec.state == SendState.refused ||
              rec.state == SendState.expired) {
            throw AppError(rec.reason ?? 'refused', refusal: true);
          }
          plan = await _plan(
            n,
            q.to,
            q.amount,
            q.fee,
            0,
            ignoreOpening: true,
            kind: q.kind,
            stakeAccount: q.account,
            contract: q.contract != null,
          );
          if (plan is Send) break;
          if (plan is CannotSend && plan.reason != 'insufficient') {
            throw AppError(plan.reason);
          }
          if (over()) throw const AppError('opening_pending');
        }
      }

      onStep?.call(SendStep.sending);
      final c = q.contract;
      final t = c != null
          ? await s.core.buildContractTx(
              to: c.deploy ? null : q.to,
              data: c.data,
              amount: q.amount,
              gas: c.gas,
              gasPrice: q.gasPrice,
              height: _stamp(n),
              sendingTime: _unix(),
              nonce: _nonce(),
            )
          : q.kind == null
          ? await s.core.buildTransfer(
              to: q.to,
              amount: q.amount,
              gasPrice: q.gasPrice,
              height: _stamp(n),
              sendingTime: _unix(),
              nonce: _nonce(),
            )
          : await s.core.buildStakeOp(
              kind: q.kind!,
              account: q.account!,
              amount: q.amount,
              gasPrice: q.gasPrice,
              height: _stamp(n),
              sendingTime: _unix(),
              nonce: _nonce(),
            );
      if (t.fee != q.fee) throw const AppError('fee_changed');
      final rec = await tracker!.start(
        bytes: t.bytes,
        hash: t.hash,
        height: t.height,
        amount: q.signedAmount,
        fee: t.fee,
        to: q.to,
        kind: _kindOf(q),
        account: q.account,
        contract: t.contract,
        data: c?.data ?? '',
        confirmed: confirmed,
      );
      notifyListeners();
      if (rec.state == SendState.refused) {
        throw AppError(rec.reason ?? 'refused', refusal: true);
      }
      return rec;
    } on AppError {
      rethrow;
    } on OtherNetwork {
      _set(Stage.blocked, 'other_network');
      throw const AppError('other_network');
    } on RepeatSend {
      throw const AppError('repeat_unconfirmed');
    } on DuplicateSend {
      throw AppError(
        q.contract != null
            ? 'contract_pending'
            : q.kind == null
            ? 'unresolved_same'
            : 'stake_pending',
      );
    } catch (e) {
      throw AppError(_code(e));
    } finally {
      wipe(phrase);
      await s.core.closeWallet().catchError((_) {});
    }
  }

  /// The chain's key state for the wallet, as last read (null: not read, or
  /// the read failed), and the registration on offer.
  KeyState? keyState;
  KeyOffer keyOffer = const NoOffer();

  Future<KeyOffer> _readKeys(NetworkInfo n) async {
    final w = wallet!;
    keyState = await api!.keys(
      w.address,
      w.keyIdsFor(n.primary.name, n.secondary.name),
    );
    await _seenOpen(w, n, keyState);
    return keyOffer = planKeys(
      net: n,
      keys: keyState,
      wallet: w,
      acct: account!,
      registrationPending: tracker!.blocksRegistration,
    );
  }

  /// Removes an ended send from the list (see [SendTracker.dismiss]).
  Future<void> dismissPending(String hash) async {
    await tracker?.dismiss(hash);
    notifyListeners();
  }

  /// What the registration on offer costs. Signs nothing; no_registration
  /// when none is on offer.
  Future<Quote> quoteRegistration({String gasPriceText = ''}) async {
    final w = wallet!;
    try {
      final n = await _network();
      final gp = gasPriceFor(n, gasPriceText);
      if (tracker!.blocksRegistration) {
        throw const AppError('registration_pending');
      }
      account = await api!.account(w.address);
      final offer = await _readKeys(n);
      final (vouched, slotPrimary) = switch (offer) {
        OfferSpare(:final slotPrimary) => (false, slotPrimary),
        OfferNewKey(:final slotPrimary) => (true, slotPrimary),
        Stuck(:final reason) => throw AppError(reason),
        NoOffer() => throw const AppError('no_registration'),
      };
      await s.core.setNetwork(n);
      final fee = await s.core.registrationFee(
        vouched: vouched,
        slotPrimary: slotPrimary,
        gasPrice: gp,
        identityPrimary: w.primaryScheme,
        identitySecondary: w.secondaryScheme,
      );
      if (available < fee) throw const AppError('insufficient');
      notifyListeners();
      return Quote(
        to: w.address,
        amount: 0,
        gasPrice: gp,
        fee: fee,
        openingFee: 0,
        plan: const Send(),
        registration: offer,
      );
    } on AppError {
      rethrow;
    } on OtherNetwork {
      _set(Stage.blocked, 'other_network');
      throw const AppError('other_network');
    } catch (e) {
      throw AppError(_code(e));
    }
  }

  Future<PendingSend> _sendRegistration(
    Quote q,
    String reason,
    Set<String> confirmed,
  ) async {
    final at = _stretch;
    final w = wallet!;
    Uint8List? phrase;
    try {
      // Decide again on fresh state before the keys are touched.
      final n = await _network();
      account = await api!.account(w.address);
      final offer = await _readKeys(n);
      final same = switch ((q.registration!, offer)) {
        (OfferSpare(slotPrimary: final a), OfferSpare(slotPrimary: final b)) =>
          a == b,
        (
          OfferNewKey(slotPrimary: final a),
          OfferNewKey(slotPrimary: final b),
        ) =>
          a == b,
        _ => false,
      };
      if (!same) throw const AppError('key_state_changed');
      if (available < q.fee) throw const AppError('insufficient');
      _stamp(n);
      final vouched = offer is OfferNewKey;
      final slotPrimary = switch (offer) {
        OfferSpare(:final slotPrimary) => slotPrimary,
        OfferNewKey(:final slotPrimary) => slotPrimary,
        _ => false,
      };
      phrase = await _readPhraseToSend(reason, at);
      final planned = w.currentIds(n.primary.name, n.secondary.name);
      final learned = await _learnKeys(phrase, n);
      if (!_same(
        planned,
        learned.currentIds(n.primary.name, n.secondary.name),
      )) {
        throw const AppError('scheme_changed');
      }
      final t = await s.core.buildRegistration(
        vouched: vouched,
        slotPrimary: slotPrimary,
        gasPrice: q.gasPrice,
        height: _stamp(n),
        sendingTime: _unix(),
        nonce: _nonce(),
      );
      if (t.fee != q.fee) throw const AppError('fee_changed');
      final rec = await tracker!.start(
        bytes: t.bytes,
        hash: t.hash,
        height: t.height,
        amount: 0,
        fee: t.fee,
        to: w.address,
        kind: vouched ? 'register_key' : 'register_spare',
        confirmed: confirmed,
      );
      keyOffer = const NoOffer();
      notifyListeners();
      if (rec.state == SendState.refused) {
        throw AppError(rec.reason ?? 'refused', refusal: true);
      }
      return rec;
    } on AppError {
      rethrow;
    } on OtherNetwork {
      _set(Stage.blocked, 'other_network');
      throw const AppError('other_network');
    } on RepeatSend {
      throw const AppError('repeat_unconfirmed');
    } on DuplicateSend {
      throw const AppError('registration_pending');
    } catch (e) {
      throw AppError(_code(e));
    } finally {
      wipe(phrase);
      await s.core.closeWallet().catchError((_) {});
    }
  }

  static bool _same(List<String>? a, List<String>? b) =>
      a != null &&
      b != null &&
      a.length == b.length &&
      [for (var i = 0; i < a.length; i++) a[i] == b[i]].every((x) => x);

  /// The network runs a scheme pair whose key ids this wallet has not
  /// derived yet: [ensureKeys] (one authenticated phrase read) learns them.
  /// Until then nothing can be planned or signed.
  bool get needsKeyRefresh {
    final w = wallet, n = net;
    return w != null &&
        n != null &&
        w.currentIds(n.primary.name, n.secondary.name) == null;
  }

  /// One authenticated phrase read that completes the wallet record: the
  /// identity's scheme names (a record from before they were stored) and the
  /// key ids of the network's schemes. The address never changes: a phrase
  /// that does not give it is wallet_mismatch and the record stays.
  Future<void> ensureKeys(String reason) async {
    final at = _stretch;
    Uint8List? phrase;
    try {
      final n = await _network();
      phrase = await _readPhrase(reason, at);
      await _learnKeys(phrase, n);
    } on AppError {
      rethrow;
    } catch (e) {
      throw AppError(_code(e));
    } finally {
      wipe(phrase);
      await s.core.closeWallet().catchError((_) {});
    }
    notifyListeners();
  }

  /// Opens the core's wallet for the stored identity on network [n] and
  /// stores what that teaches. Leaves the core's wallet open.
  Future<WalletInfo> _learnKeys(Uint8List phrase, NetworkInfo n) async {
    final w = wallet!;
    _openedBy = null;
    await s.core.setNetwork(n);
    WalletInfo o;
    if (w.hasSchemes) {
      o = await s.core.openWallet(
        phrase,
        identityPrimary: w.primaryScheme,
        identitySecondary: w.secondaryScheme,
      );
    } else {
      // A record from before scheme names: created under the network's
      // schemes unless one was replaced since - then search the roster.
      o = await s.core.openWallet(phrase);
      if (o.address != w.address) {
        final (p, sec) = await s.core.findIdentitySchemes(
          phrase,
          w.primaryKeyId,
          w.secondaryKeyId,
        );
        o = await s.core.openWallet(
          phrase,
          identityPrimary: p,
          identitySecondary: sec,
        );
      }
    }
    if (o.address != w.address ||
        o.primaryKeyId != w.primaryKeyId ||
        o.secondaryKeyId != w.secondaryKeyId) {
      throw const AppError('wallet_mismatch');
    }
    final merged = WalletInfo(
      address: w.address,
      primaryKeyId: w.primaryKeyId,
      secondaryKeyId: w.secondaryKeyId,
      primaryScheme: o.primaryScheme,
      secondaryScheme: o.secondaryScheme,
      current: {...w.current, ...o.current},
    );
    // Removed meanwhile: its record must not come back.
    if (s.desktop && wallet?.address != w.address) {
      throw const AppError('not_authenticated');
    }
    if (!w.hasSchemes || merged.current.length != w.current.length) {
      await saveWalletInfo(s.store, merged);
    }
    wallet = merged;
    return merged;
  }

  /// The phrase's words, after the device's lock check.
  Future<String> revealPhrase(String reason) async {
    try {
      final b = await _readPhrase(reason, _stretch);
      final words = utf8.decode(b);
      wipe(b);
      return words;
    } catch (e) {
      throw AppError(_code(e));
    }
  }

  /// Removes the phrase and the wallet from the phone and forgets the network
  /// it was bound to. Its unresolved sends stay recorded under its address.
  Future<void> deleteWallet() async {
    _adoption++;
    _endRequests();
    await s.core.closeWallet().catchError((_) {});
    try {
      if (wallet != null) await _keepSends(wallet!);
      await s.secrets.delete();
      await saveWalletInfo(s.store, null);
      await s.store.set(keyChainTag, null);
    } catch (e) {
      throw AppError(_code(e));
    }
    await tracker?.retire();
    wallet = null;
    tracker = null;
    account = null;
    history = [];
    await boot();
  }
}
