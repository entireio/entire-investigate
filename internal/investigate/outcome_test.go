package investigate

import (
	"bytes"
	"context"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	"github.com/entireio/cli/cmd/entire/cli/agent/spawn"
)

func TestReportTurnFailures(t *testing.T) {
	t.Parallel()
	failed := func(agent string) TurnStance {
		return TurnStance{Agent: agent, Stance: stanceUnknown, Failed: true, Note: "exit error: status 1"}
	}
	finished := func(agent string) TurnStance { return TurnStance{Agent: agent, Stance: stanceApprove} }
	for name, tc := range map[string]struct {
		outcome LoopOutcome
		stances []TurnStance
		err     string
		printed string // "" for nothing at all
	}{
		"cancelled by the operator":  {OutcomeCancelled, []TurnStance{failed("codex")}, "", ""},
		"failed once, then finished": {OutcomeQuorum, []TurnStance{failed("codex"), finished("codex")}, "", ""},
		"one of two never finished":  {OutcomeStalled, []TurnStance{failed("codex"), finished("claude-code")}, "", "codex never finished a turn"},
		"none finished":              {OutcomePaused, []TurnStance{failed("codex")}, "no agent finished a turn", "codex never finished a turn"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var stderr bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetErr(&stderr)

			err := reportTurnFailures(cmd, LoopResult{Outcome: tc.outcome, State: &RunState{Stances: tc.stances}}, nil)

			if tc.err == "" {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, tc.err)
			}
			if tc.printed == "" {
				require.Empty(t, stderr.String())
			} else {
				require.Contains(t, stderr.String(), tc.printed)
			}
		})
	}
}

func TestFixIsSuggestedOnlyWhereItCanHelp(t *testing.T) {
	t.Parallel()
	const fix = "entire investigate fix"
	for name, tc := range map[string]struct {
		outcome LoopOutcome
		agents  []string
		want    bool
	}{
		"quorum":              {OutcomeQuorum, []string{"codex", "devin"}, true},
		"stalled":             {OutcomeStalled, []string{"codex"}, true},
		"quorum, Devin alone": {OutcomeQuorum, []string{"devin"}, false},
		"paused":              {OutcomePaused, []string{"codex"}, false},
		"cancelled":           {OutcomeCancelled, []string{"codex"}, false},
		"failed":              {OutcomeFailed, []string{"codex"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := LocalManifest{RunID: "aaaaaaaaaaaa", Outcome: string(tc.outcome), Agents: tc.agents, FindingsContent: "found"}
			require.Equal(t, tc.want, fixSuggested(m))
			var list bytes.Buffer
			printInvestigateFindingsList(&list, []LocalManifest{m})
			if tc.want {
				require.Contains(t, list.String(), fix)
			} else {
				require.NotContains(t, list.String(), fix)
			}
		})
	}
}

func TestRunInvestigateLoop_AnAgentThatCannotStartFailsTheRun(t *testing.T) {
	t.Parallel()
	findings, storeDir := makeLoopFiles(t, "121212121212")
	in := LoopInput{RunID: "121212121212", Topic: "test", Agents: []string{"codex"}, MaxTurns: 1, FindingsDoc: findings}

	res, err := RunInvestigateLoop(context.Background(), in, LoopDeps{
		SpawnerFor: func(string) spawn.Spawner { return nil },
		States:     NewStateStoreWithDir(storeDir),
	})

	require.NoError(t, err)
	require.Equal(t, OutcomeFailed, res.Outcome)
}

func TestRetakeFailedTurns(t *testing.T) {
	t.Parallel()
	turns := func(failed ...bool) (stances []TurnStance) {
		for i, f := range failed {
			stances = append(stances, TurnStance{Turn: i + 1, Failed: f})
		}
		return stances
	}
	for name, tc := range map[string]struct {
		state      RunState
		turn, next int
	}{
		"finished turns count":     {RunState{Turn: 3, NextAgentIdx: 1, Stances: turns(false, true, false)}, 3, 1},
		"the two it paused on":     {RunState{Turn: 3, NextAgentIdx: 0, Stances: turns(false, true, true)}, 1, 1},
		"none finished":            {RunState{Turn: 2, NextAgentIdx: 1, Stances: turns(true, true)}, 0, 0},
		"a state file with turn 0": {RunState{Stances: []TurnStance{{Failed: true}, {Failed: true}}}, 0, 0},
		"retaken and failed again": {RunState{Turn: 2, NextAgentIdx: 1, Stances: append(turns(false, true), TurnStance{Turn: 2, Failed: true})}, 1, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tc.state.Agents = []string{"codex", "devin"}
			tc.state.CompletedRounds = tc.state.Turn / 2
			stances := len(tc.state.Stances)
			retakeFailedTurns(&tc.state)
			require.Equal(t, tc.turn, tc.state.Turn)
			require.Equal(t, tc.next, tc.state.NextAgentIdx)
			require.Equal(t, tc.turn/2, tc.state.CompletedRounds)
			require.Len(t, tc.state.Stances, stances)
		})
	}
}
