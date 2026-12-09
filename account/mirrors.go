package account

// ReloadMirrors replaces the read-side aggregates after a change of durable
// state. Holding the staking and account locks together publishes one snapshot.
func ReloadMirrors() {
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	reloadMirrorsLocked()
}
func reloadMirrorsLocked() {
	if liveStaking.kv == nil {
		return
	}
	var delegated [256]Delegated
	for n := 1; n < 256; n++ {
		if b := liveStaking.read(TypeDelegated, string(KeyDelegated(n))); b != nil {
			delegated[n] = decoded(DecodeDelegated(b))
		}
	}
	var totals SupplyTotals
	if b := nativeAccounts.read(TypeSupplyTotals, ""); b != nil {
		totals = decoded(DecodeSupplyTotals(b))
	}
	var breaks []int64
	if b := nativeAccounts.read(TypeSchemeBreaks, ""); b != nil {
		breaks = decoded(DecodeSchemeBreaks(b))
	}
	liveStaking.delegated = delegated
	nativeAccounts.totals, nativeAccounts.breaks = totals, breaks
	liveStaking.youngStart = 0
	operatorTouched, stakersBefore = [256]bool{}, [256]parentStakers{}
	BumpStakingGeneration()
}
func setStoreLocked(kv KV) {
	r := recordStore{kv: kv}
	nativeAccounts = accountFamily{recordStore: r, policyDue: dueIndex{recordStore: r, typ: TypePolicyDueIndex}, bindExpiry: dueIndex{recordStore: r, typ: TypeBindExpiryIndex}}
	liveStaking = stakingFamily{recordStore: r, expiry: orderedIndex{recordStore: r, typ: TypeLockExpiryIndex}, young: orderedIndex{recordStore: r, typ: TypeYoungLockIndex}, pacing: orderedIndex{recordStore: r, typ: TypePacingExpiryIndex}, candidates: orderedIndex{recordStore: r, typ: TypeOperatorCandidateIndex}}
	dexState = dexFamily{recordStore: r}
}
