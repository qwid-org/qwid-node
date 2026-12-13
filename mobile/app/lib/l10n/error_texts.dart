import 'app_localizations.dart';

/// Texts for the codes the app shows: the Go core's error codes
/// (mobile/core), the API client's, and the send planner's reasons. A code
/// without a text of its own gets the generic one - never the raw code.
String coreErrorText(AppLocalizations l, String code) => switch (code) {
    'phrase_word_count' => l.errPhraseWordCount,
    'phrase_unknown_word' => l.errPhraseUnknownWord,
    'phrase_checksum' => l.errPhraseChecksum,
    'recipient_format' => l.errRecipientFormat,
    'recipient_reserved' => l.errRecipientReserved,
    'recipient_self' => l.errRecipientSelf,
    'amount_format' => l.errAmountFormat,
    'amount_range' => l.errAmountRange,
    'gas_price_range' => l.errGasPriceRange,
    'tx_field' => l.errTxField,
    'wallet_closed' => l.errWalletClosed,
    'selftest_liboqs' => l.errSelftestLiboqs,
    'selftest_vectors' => l.errSelftestVectors,
    'network_invalid' => l.errNetworkInvalid,
    'unreachable' => l.errUnreachable,
    'busy' => l.errBusy,
    'rate_limited' => l.errBusy,
    'bad_answer' => l.errBadAnswer,
    'node_unavailable' => l.errNodeUnavailable,
    'insecure_address' => l.errInsecureAddress,
    'no_api' => l.errNoApi,
    'other_network' => l.errOtherNetwork,
    'wallet_mismatch' => l.errWalletMismatch,
    'not_authenticated' => l.errNotAuthenticated,
    'no_device_lock' => l.errNoDeviceLock,
    'send_in_progress' => l.errSendInProgress,
    'store_unreadable' => l.errStoreUnreadable,
    'insufficient' => l.errInsufficient,
    'policy_account' => l.errPolicyAccount,
    'bound_elsewhere' => l.errBoundElsewhere,
    'scheme_paused' => l.errSchemePaused,
    'other_keys' => l.errOtherKeys,
    'keys_unavailable' => l.errKeysUnavailable,
    'opening_pending' => l.errOpeningPending,
    'unresolved_same' => l.errUnresolvedSame,
    'fee_changed' => l.errFeeChanged,
    _ => l.errGeneric,
  };

/// Texts for the API's refusal reasons (docs/api-v1.md, POST /v1/transactions).
String refusalText(AppLocalizations l, String reason) => switch (reason) {
    'pool_full' => l.refPoolFull,
    'insufficient_funds' => l.refInsufficientFunds,
    'height_window' => l.refHeightWindow,
    'not_verified' => l.refNotVerified,
    'banned' => l.refBanned,
    'hold_fee' => l.refHoldFee,
    'busy' => l.errBusy,
    'refused' => l.refRefused,
    'malformed' => l.refMalformed,
    _ => l.refRefused,
  };

/// Every code [coreErrorText] has a text of its own for.
const knownErrorCodes = ['phrase_word_count', 'phrase_unknown_word', 'phrase_checksum', 'recipient_format', 'recipient_reserved', 'recipient_self', 'amount_format', 'amount_range', 'gas_price_range', 'tx_field', 'wallet_closed', 'selftest_liboqs', 'selftest_vectors', 'network_invalid', 'unreachable', 'busy', 'rate_limited', 'bad_answer', 'node_unavailable', 'insecure_address', 'no_api', 'other_network', 'wallet_mismatch', 'not_authenticated', 'no_device_lock', 'send_in_progress', 'store_unreadable', 'insufficient', 'policy_account', 'bound_elsewhere', 'scheme_paused', 'other_keys', 'keys_unavailable', 'opening_pending', 'unresolved_same', 'fee_changed'];

/// Every reason [refusalText] has a text of its own for.
const knownRefusalReasons = ['pool_full', 'insufficient_funds', 'height_window', 'not_verified', 'banned', 'hold_fee', 'busy', 'refused', 'malformed'];
