// Package validate checks a training week against the store and the person.
// It is the agent's validation tool and the gate on submit: a plan that has
// errors is refused and the findings name what to change.
//
// Everything here is a query over the store or over the person, never a
// judgement about training. A check is a guarantee and an instruction is a
// hope, so whatever can be stated as arithmetic or as a lookup is checked here,
// and whatever needs judgement is left to the agent.
//
// # The calibration rule
//
// The checks are calibrated against weeks that were actually trained. If a
// check fails a known-good week, the check is wrong, not the week: a validator
// never run against real weeks is a list of opinions. `go run ./cmd/validate
// -all -pins <file>` runs it against every stored week and compares the errors
// with the reviewed set pinned in the file.
//
// # What is deliberately not checked
//
// Whether a load should have gone up. That is the agent's judgement, and
// encoding it here would be teaching code to read a training decision.
package validate
