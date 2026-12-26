package runnerv1

import "testing"

func TestAnAmountOfDollarsNeverLooksLikeNothing(t *testing.T) {
	for amount, want := range map[float64]string{
		0: "$0.00", 1e-300: "less than $0.0001", 0.00009: "less than $0.0001", 0.0001: "$0.0001", 0.00125: "$0.00125", 0.01: "$0.01", 12.4: "$12.40", 1e300: "$1e+300",
	} {
		if got := FormatAmount(UnitUSD, amount); got != want {
			t.Errorf("%v dollars = %q, want %q", amount, got, want)
		}
	}
}
