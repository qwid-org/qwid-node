package genesis

import "testing"

// Stage 3E section 5: genesis default schemes must be fixed-length - a
// variable-length scheme (Falcon-512, Falcon-1024) in either slot is refused,
// whatever the key lengths.
func TestGenesisRefusesVariableLengthDefaults(t *testing.T) {
	for _, c := range [][2]string{
		{"Falcon-512", "MAYO-2"},
		{"Falcon-padded-512", "Falcon-1024"},
		{"Falcon-1024", "MAYO-2"},
	} {
		if err := genesisSchemesRefusal(c[0], c[1]); err == nil {
			t.Errorf("genesis defaults %s / %s were accepted", c[0], c[1])
		}
	}
	if err := genesisSchemesRefusal("Falcon-padded-1024", "MAYO-2"); err != nil {
		t.Fatalf("control: fixed-length defaults refused: %v", err)
	}
}
