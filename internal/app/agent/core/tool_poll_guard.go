package core

import (
	"fmt"
	"strings"
)

const (
	// jobOutputWarnAt / jobOutputStopAt bound consecutive unchanged job_output
	// polls of the same running shell: a warning first, then the turn stops.
	jobOutputWarnAt = 3
	jobOutputStopAt = 8
)

// jobPollState tracks the last job_output result of one background shell and
// how many consecutive polls returned the same running state.
type jobPollState struct {
	sig       string
	unchanged int
	warned    bool
}

// jobOutputSnapshot extracts the status and output fields of a job_output
// result. Non-map results (including recoverable error wrappers) are ignored.
func jobOutputSnapshot(out any) (status, output string, ok bool) {
	m, ok := out.(map[string]interface{})
	if !ok {
		return "", "", false
	}
	status, _ = m["status"].(string)
	output, _ = m["output"].(string)
	return status, output, true
}

// observeJobOutput tracks job_output results per shell for the polling guard.
// Repeated identical running/no-output results produce a warning first and a
// fatal error (which stops the turn) once the streak crosses the limit.
func (d *toolDedupState) observeJobOutput(args map[string]any, out any) (warn string, err error) {
	if d == nil {
		return "", nil
	}
	shellID, _ := args["shell_id"].(string)
	if strings.TrimSpace(shellID) == "" {
		return "", nil
	}
	status, output, ok := jobOutputSnapshot(out)
	if !ok {
		return "", nil
	}
	d.pollMu.Lock()
	defer d.pollMu.Unlock()
	if d.jobPolls == nil {
		d.jobPolls = map[string]jobPollState{}
	}
	if status != "running" {
		delete(d.jobPolls, shellID)
		return "", nil
	}
	st := d.jobPolls[shellID]
	sig := status + "\x00" + output
	if st.sig == sig {
		st.unchanged++
	} else {
		st = jobPollState{sig: sig}
	}
	if st.unchanged >= jobOutputStopAt {
		msg := fmt.Sprintf("job_output for background shell %s returned the same running/no-output result %d polls in a row with no state change; stopping the turn to avoid an endless poll loop. Wait for the completion notification, use a single bounded blocking wait, or stop the shell with job_kill", shellID, st.unchanged)
		d.jobPolls[shellID] = st
		if d.stopReason == "" {
			d.stopReason = msg
			d.stopOutcome = TurnOutcomeLoopGuard
		}
		return "", fmt.Errorf("%s", msg)
	}
	if st.unchanged >= jobOutputWarnAt && !st.warned {
		st.warned = true
		warn = fmt.Sprintf("job_output for background shell %s returned the same running/no-output result %d polls in a row. Do not keep polling in a tight loop: the shell sends a completion notification, or run a single bounded blocking wait (for example Bash with a timeout argument running a bounded `until`), or stop the shell with job_kill", shellID, st.unchanged)
	}
	d.jobPolls[shellID] = st
	return warn, nil
}
