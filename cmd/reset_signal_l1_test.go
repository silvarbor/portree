package cmd

import "testing"

func TestSignalTarget(t *testing.T) {
	for _, tc := range []struct{ pid, pgid, want int }{
		{42, 40, -40},
		{42, 42, -42},
		{42, 1, 42},
		{42, 0, 42},
	} {
		if got := signalTarget(tc.pid, tc.pgid); got != tc.want {
			t.Errorf("signalTarget(%d, %d) = %d, want %d", tc.pid, tc.pgid, got, tc.want)
		}
	}
}
