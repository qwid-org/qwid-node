package services

// Test hooks for the external test package services_test, which may import
// transactionServices (it imports services): R2-COORD-01's kill point.
var (
	RunBelowTipForTest = runBelowTip
	FaultOnceForTest   = faultOnce
	RestartForTest     = restart
	LastBlockOfForTest = lastBlockOf
)
