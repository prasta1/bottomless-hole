package tracker

import "testing"

func TestPrivacyScore(t *testing.T) {
	// No leaks -> perfect score, no factors.
	if s, f := PrivacyScore(nil); s != 100 || len(f) != 0 {
		t.Errorf("empty = %d/%v, want 100/[]", s, f)
	}

	leaked := []Attribution{
		{Owner: "Google", Prevalence: 0.82, Known: true},                      // 4 + round(4.92)=5      -> 9
		{Owner: "EvilFP", Prevalence: 0.5, Fingerprinting: true, Known: true}, // 4 + round(3)=3 + 4     -> 11
	}
	s, f := PrivacyScore(leaked)
	if s != 80 { // 100 - 9 - 11
		t.Errorf("score = %d, want 80", s)
	}
	// Worst (most negative) first: EvilFP (-11) before Google (-9).
	if len(f) != 2 || f[0].Delta != -11 || f[1].Delta != -9 {
		t.Errorf("factors = %+v, want [-11,-9]", f)
	}
}

func TestPrivacyScoreFloor(t *testing.T) {
	var many []Attribution
	for i := 0; i < 50; i++ {
		many = append(many, Attribution{Owner: "X", Prevalence: 1, Fingerprinting: true, Known: true})
	}
	if s, _ := PrivacyScore(many); s != 0 {
		t.Errorf("score = %d, want 0 (clamped)", s)
	}
}
