package v1alpha1

// severity orders states for rollup: Failed > Waiting > Running > Pending > Succeeded > Skipped.
var severity = map[State]int{
	Skipped:   0,
	Succeeded: 1,
	Pending:   2,
	Running:   3,
	Waiting:   4,
	Failed:    5,
}

// Worst rolls states up (AppRun from its steps, Run from its AppRuns). No states gives Pending.
func Worst(states ...State) State {
	if len(states) == 0 {
		return Pending
	}
	w := states[0]
	for _, s := range states[1:] {
		if severity[s] > severity[w] {
			w = s
		}
	}
	return w
}

// StepStates returns the states of steps, in order.
func StepStates(steps []StepStatus) []State {
	out := make([]State, len(steps))
	for i, s := range steps {
		out[i] = s.State
	}
	return out
}
