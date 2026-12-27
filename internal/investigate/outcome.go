package investigate

import (
	"errors"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/entireio/entire-investigate/internal/devin"
)

// anyTurnFinished reports whether some turn of the run ended with a stance.
func anyTurnFinished(state *RunState) bool {
	return slices.ContainsFunc(state.Stances, func(s TurnStance) bool { return !s.Failed })
}

// judgeResult turns a run that ended without any findings into a failed one:
// agents can record a stance and still leave the document as it was seeded.
// Results without a state (the loop never ran) are left alone.
func judgeResult(result LoopResult) LoopResult {
	terminal := result.Outcome == OutcomeQuorum || result.Outcome == OutcomeStalled
	if !terminal || result.State == nil {
		return result
	}
	if !slices.ContainsFunc(result.State.Stances, func(s TurnStance) bool { return s.PlanChanged }) {
		result.Outcome = OutcomeFailed
	}
	return result
}

// reportTurnFailures tells the operator which agents had no part in the result,
// and why. The loop discards what agents print, so nothing else says it. The
// error is non-nil when there is no result: nobody finished a turn, or nobody
// wrote findings. A cancelled run is the operator's own doing, so it is neither.
func reportTurnFailures(cmd *cobra.Command, result LoopResult, silentErr func(error) error) error {
	w := cmd.ErrOrStderr()
	if result.State == nil || result.Outcome == OutcomeCancelled {
		return nil
	}
	finished := map[string]bool{}
	reason := map[string]string{} // the last one
	var failed []string
	for _, s := range result.State.Stances {
		if !s.Failed {
			finished[s.Agent] = true
			continue
		}
		if _, seen := reason[s.Agent]; !seen {
			failed = append(failed, s.Agent)
		}
		reason[s.Agent] = s.Note
		if s.Note == noteMissingPending {
			reason[s.Agent] = "it ended without recording a stance"
		}
	}
	failed = slices.DeleteFunc(failed, func(agent string) bool { return finished[agent] })

	var err error
	switch {
	case !anyTurnFinished(result.State):
		err = errors.New("no agent finished a turn")
	case result.Outcome == OutcomeFailed:
		err = errors.New("no agent wrote any findings")
	case len(failed) == 0:
		return nil
	}
	fmt.Fprintln(w)
	if err != nil {
		fmt.Fprintf(w, "Investigation failed: %v.\n", err)
	}
	for _, agent := range failed {
		fmt.Fprintf(w, "%s never finished a turn: %s\n", agent, reason[agent])
	}
	if slices.Contains(failed, devin.AgentName) || err != nil && finished[devin.AgentName] {
		fmt.Fprintln(w, devinFailedHint)
	}
	if err == nil {
		return nil
	}
	cmd.SilenceUsage = true
	return wrapSilent(silentErr, err)
}

// fixSuggested reports whether to point at `entire investigate fix` for a run.
// Unfinished runs are to be resumed, failed ones have nothing to apply, and
// `fix` starts Claude Code, which someone who only used Devin may not have.
func fixSuggested(m LocalManifest) bool {
	switch m.Outcome {
	case string(OutcomePaused), string(OutcomeCancelled), string(OutcomeFailed):
		return false
	}
	return !onlyDevin(m.Agents)
}

func onlyDevin(agents []string) bool {
	return len(agents) > 0 && !slices.ContainsFunc(agents, func(a string) bool { return a != devin.AgentName })
}
