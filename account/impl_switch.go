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
		if b := liveStaking.read(nil, TypeDelegated, string(KeyDelegated(n))); b != nil {
			delegated[n] = decoded(DecodeDelegated(b))
		}
	}
	var totals SupplyTotals
	if b := nativeAccounts.read(nil, TypeSupplyTotals, ""); b != nil {
		totals = decoded(DecodeSupplyTotals(b))
	}
	var breaks []int64
	if b := nativeAccounts.read(nil, TypeSchemeBreaks, ""); b != nil {
		breaks = decoded(DecodeSchemeBreaks(b))
	}
	liveStaking.delegated = delegated
	nativeAccounts.totals, nativeAccounts.breaks = totals, breaks
	liveStaking.youngStart = 0
	operatorTouched, stakersBefore = [256]bool{}, [256]parentStakers{}
	BumpStakingGeneration()
}
func useStoreImplForTest(kv KV) func() {
	if kv == nil {
		panic("native store missing")
	}
	stakingRWMutex.Lock()
	accountsRWMutex.Lock()
	dexRWMutex.Lock()
	a, s, d := nativeAccounts, liveStaking, dexState
	touched, before := operatorTouched, stakersBefore
	setStoreLocked(kv)
	dexRWMutex.Unlock()
	accountsRWMutex.Unlock()
	stakingRWMutex.Unlock()
	restore := func() {
		stakingRWMutex.Lock()
		accountsRWMutex.Lock()
		dexRWMutex.Lock()
		nativeAccounts, liveStaking, dexState = a, s, d
		operatorTouched, stakersBefore = touched, before
		BumpStakingGeneration()
		dexRWMutex.Unlock()
		accountsRWMutex.Unlock()
		stakingRWMutex.Unlock()
	}
	defer func() {
		if fault := recover(); fault != nil {
			restore()
			panic(fault)
		}
	}()
	ReloadMirrors()
	return restore
}

// UsesStore selects the native persist path during the rollout.
func UsesStore() bool {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	return nativeAccounts.kv != nil
}

func setStoreLocked(kv KV) {
	r := recordStore{kv: kv}
	nativeAccounts = accountFamily{recordStore: r, policyDue: dueIndex{recordStore: r, typ: TypePolicyDueIndex}, bindExpiry: dueIndex{recordStore: r, typ: TypeBindExpiryIndex}}
	liveStaking = stakingFamily{recordStore: r, young: orderedIndex{recordStore: r, typ: TypeYoungLockIndex}, pacing: orderedIndex{recordStore: r, typ: TypePacingExpiryIndex}, candidates: orderedIndex{recordStore: r, typ: TypeOperatorCandidateIndex}}
	dexState = dexFamily{recordStore: r}
}
