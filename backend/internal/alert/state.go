package alert

import "time"

// State is the live state of one rule on one host.
type State string

// States. Resolved is a property of the finished event; the live state then
// returns to OK.
const (
	OK      State = "ok"
	Pending State = "pending"
	Firing  State = "firing"
)

// Observation is what one evaluation learned about a rule on a host.
type Observation struct {
	// HasData is false when there is no fresh sample. Missing data is never
	// read as zero, as healthy or as breaching.
	HasData  bool
	Breached bool
	// BreachStart and Latest are the first and last sample of the current
	// uninterrupted run of breaching samples.
	BreachStart time.Time
	Latest      time.Time
}

// Next computes the state that follows from an observation:
//
//	ok      -> pending  breached, not yet for the whole window
//	ok      -> firing   breached for the whole window (or window is zero)
//	pending -> firing   the breach has lasted the whole window
//	pending -> ok       recovered, or data stopped so the run is unproven
//	firing  -> ok       recovered (the event is resolved)
//	firing  -> firing   still breached, or no data: silence is not recovery
func Next(current State, o Observation, window time.Duration) State {
	switch {
	case !o.HasData:
		if current == Firing {
			return Firing
		}
		return OK
	case !o.Breached:
		return OK
	case current == Firing || o.Latest.Sub(o.BreachStart) >= window:
		return Firing
	default:
		return Pending
	}
}
