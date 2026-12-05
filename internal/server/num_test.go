package server

import "testing"

// A number that may be missing is a pointer, and a template inside {{with}}
// hands the pointer to Num. It is the number that is written, never where
// the number is kept: a price sign once said "0x149658639708 km".
func TestNumWritesTheNumberAPointerPointsTo(t *testing.T) {
	km := int64(123400)
	days := 7
	year := int16(2019)
	var none *int64
	for _, c := range []struct {
		in   any
		want string
	}{
		{&km, "123400"}, {km, "123400"}, {&days, "7"}, {&year, "2019"}, {none, ""}, {"1.5", "1.5"}, {2.0, "2"},
	} {
		if got := (pageData{}).Num(c.in); got != c.want {
			t.Errorf("Num(%T) = %q, want %q", c.in, got, c.want)
		}
	}
}
