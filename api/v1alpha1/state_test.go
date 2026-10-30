package v1alpha1

import "testing"

func TestWorst(t *testing.T) {
	for _, tc := range []struct {
		in   []State
		want State
	}{
		{nil, Pending},
		{[]State{Skipped}, Skipped},
		{[]State{Skipped, Succeeded}, Succeeded},
		{[]State{Succeeded, Pending}, Pending},
		{[]State{Pending, Running, Succeeded}, Running},
		{[]State{Running, Waiting}, Waiting},
		{[]State{Waiting, Failed, Skipped}, Failed},
	} {
		if got := Worst(tc.in...); got != tc.want {
			t.Errorf("Worst(%v) = %s, want %s", tc.in, got, tc.want)
		}
	}
}
