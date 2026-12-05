package discovery

import "testing"

func TestRenderExhibitNumber(t *testing.T) {
	cases := []struct {
		side ExhibitSide
		n    int
		want string
	}{
		{sideNumerals, 1, "1"},
		{sideNumerals, 10, "10"},
		{sideLetters, 1, "A"},
		{sideLetters, 26, "Z"},
		{sideLetters, 27, "AA"},
		{sideLetters, 28, "AB"},
		{sideLetters, 52, "AZ"},
		{sideLetters, 53, "BA"},
	}
	for _, c := range cases {
		got, err := renderExhibitNumber(c.side, c.n)
		if err != nil || got != c.want {
			t.Fatalf("%s %d: got %q %v want %q", c.side, c.n, got, err, c.want)
		}
	}
}

func TestSideFromClientPosition(t *testing.T) {
	if s, ok := sideFromClientPosition("Petitioner"); !ok || s != sideNumerals {
		t.Fatalf("petitioner: %v %v", s, ok)
	}
	if s, ok := sideFromClientPosition("respondent"); !ok || s != sideLetters {
		t.Fatalf("respondent: %v %v", s, ok)
	}
	if _, ok := sideFromClientPosition(""); ok {
		t.Fatal("blank should ask")
	}
	if _, ok := sideFromClientPosition("intervenor"); ok {
		t.Fatal("unknown should ask")
	}
}
