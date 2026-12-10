package common

import "testing"

// HOSTSUPPLY-11: DELEGATED_ACCOUNT and REWARD_PERCENTAGE are range-checked
// before the int16 cast - 65,736 wrapped to 200 and -1 was accepted.
func TestOperatorEnvRange(t *testing.T) {
	for _, bad := range [][2]string{
		{"-1", "200"}, {"0", "200"}, {"256", "200"}, {"65736", "200"}, {"x", "200"},
		{"1", "-1"}, {"1", "501"}, {"1", "65736"}, {"1", ""},
	} {
		if da, rp, err := operatorEnv(bad[0], bad[1]); err == nil {
			t.Errorf("DELEGATED_ACCOUNT=%s REWARD_PERCENTAGE=%s accepted as %d, %d", bad[0], bad[1], da, rp)
		}
	}
	for _, good := range []struct {
		da, rp       string
		wantDA, rp16 int16
	}{{"1", "0", 1, 0}, {"255", "500", 255, 500}, {"7", "200", 7, 200}} {
		da, rp, err := operatorEnv(good.da, good.rp)
		if err != nil || da != good.wantDA || rp != good.rp16 {
			t.Errorf("DELEGATED_ACCOUNT=%s REWARD_PERCENTAGE=%s: %d, %d, %v", good.da, good.rp, da, rp, err)
		}
	}
}
