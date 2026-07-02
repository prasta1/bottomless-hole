package tracker

import "testing"

// TestDefaultLoadsEmbedded checks the compiled-in dataset parses and resolves a
// known seed entry. If this fails, tracker_db.json is malformed.
func TestDefaultLoadsEmbedded(t *testing.T) {
	c := Default()
	if a := c.Lookup("doubleclick.net"); !a.Known || a.Owner == "" {
		t.Errorf("embedded lookup of doubleclick.net = %+v, want a known owner", a)
	}
}
