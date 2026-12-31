package investigate_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/entireio/cli/cmd/entire/cli/agent/types"

	"github.com/entireio/entire-investigate/internal/bridge"
	"github.com/entireio/entire-investigate/internal/config"
	"github.com/entireio/entire-investigate/internal/investigate"
)

// standInDevin puts a `devin` on PATH that records how it was started and then
// takes its turn as a real agent would: it edits the findings and approves.
// It returns the folder with the recorded `args` and `prompt`.
func standInDevin(t *testing.T) string {
	t.Helper()
	record := t.TempDir()
	standIn(t, "devin", `
for a in "$@"; do printf '[%s]' "$a"; done > "`+record+`/args"
cat > "`+record+`/prompt"
printf '%s' "$ENTIRE_INVESTIGATE_FINDINGS_DOC" > "`+record+`/findings"
`+writesFindings+approves)
	return record
}

const (
	writesFindings = `echo "somebody was here" >> "$ENTIRE_INVESTIGATE_FINDINGS_DOC"
`
	approves = `state=$(sed '1s/{/{"pending_turn":{"stance":"approve"},/' "$ENTIRE_INVESTIGATE_STATE_DOC")
printf '%s' "$state" > "$ENTIRE_INVESTIGATE_STATE_DOC"
`
)

// standIn puts a shell script on PATH in place of an agent.
func standIn(t *testing.T, name, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in agent is a shell script")
	}
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script), 0o755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func runWithDevin(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	return runInvestigate(t, append([]string{"--agents", "devin", "--max-turns", "1", seedArg(t, "why is it slow")}, args...)...)
}

func runInvestigate(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	deps := investigate.Deps{
		GetAgentsWithHooksInstalled: func(context.Context) []types.AgentName {
			return []types.AgentName{"claude-code", "devin"}
		},
		NewSilentError: silentPassthrough,
		SpawnerFor:     bridge.SpawnerFor,
	}
	var out, errOut bytes.Buffer
	cmd := investigate.NewCommand(deps)
	cmd.SetArgs(args)
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	err = cmd.ExecuteContext(context.Background())
	return out.String(), errOut.String(), err
}

func TestDevin_TakesATurnWithoutSkippingApprovals(t *testing.T) {
	repo := setupInvestigateRepo(t)
	saveConfigForDevin(t)
	record := standInDevin(t)

	stdout, stderr, err := runWithDevin(t)

	require.NoError(t, err, stderr)
	require.Equal(t, "[-p]", readFile(t, record, "args"), "approvals and the trust check stay on unless asked")
	require.Contains(t, readFile(t, record, "prompt"), "You are agent: devin")
	require.Contains(t, stdout, "Stance: approve")
	require.Contains(t, stderr, "--devin-permission-mode dangerous")
	findings := readFile(t, record, "findings")
	require.Contains(t, readFile(t, record, "prompt"), findings)
	runs := filepath.Dir(filepath.Dir(findings))
	require.Contains(t, stderr, `"Write(`+runs+`/**)"`, "the rule has to name the path that Devin is told to write to")
	// The temporary folder can be a symlink, as on macOS.
	runs, err = filepath.EvalSymlinks(runs)
	require.NoError(t, err)
	repo, err = filepath.EvalSymlinks(repo)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(repo, ".git", "entire-investigations"), runs)
	require.Contains(t, stderr, "Devin only runs in a folder it trusts")
	require.NotContains(t, stderr, "checks disabled", "that is about the other agents")
	require.NotContains(t, stdout, "investigate fix", "it starts Claude Code")
}

func TestDevin_FailedRunsSayWhy(t *testing.T) {
	const exits1 = "echo 'workspace not trusted' >&2; exit 1\n"
	for name, tc := range map[string]struct {
		devin, turns string
		outcome, why string
		reason       string
	}{
		"exits 1":                 {exits1, "1", "failed", "no agent finished a turn", "devin never finished a turn: exit error: status 1"},
		"may not write":           {"echo done\n", "1", "failed", "no agent finished a turn", "devin never finished a turn: it ended without"},
		"exits 1 twice":           {exits1, "2", "paused", "no agent finished a turn", "devin never finished a turn: exit error: status 1"},
		"approves without a word": {approves, "1", "failed", "no agent wrote any findings", ""},
	} {
		t.Run(name, func(t *testing.T) {
			setupInvestigateRepo(t)
			saveConfigForDevin(t)
			standIn(t, "devin", tc.devin)

			stdout, stderr, err := runWithDevin(t, "--max-turns", tc.turns)

			require.EqualError(t, err, tc.why)
			require.Contains(t, stderr, "Investigation failed: "+tc.why)
			require.Contains(t, stderr, tc.reason)
			require.Contains(t, stderr, "Devin has to be allowed to write findings")
			require.Contains(t, stdout, "Outcome: "+tc.outcome)
			require.NotContains(t, stdout, "Investigation complete")
			require.NotContains(t, stdout, "investigate fix")
		})
	}
}

// The first run of someone who hasn't let Devin write yet: it pauses, they fix
// it, and what the pause told them to run takes the failed turns again.
func TestDevin_AFixedRunResumes(t *testing.T) {
	repo := setupInvestigateRepo(t)
	saveConfigForDevin(t)
	standIn(t, "devin", "exit 1\n")
	stdout, _, err := runWithDevin(t, "--max-turns", "2")
	require.Error(t, err)
	hint := regexp.MustCompile("entire investigate --continue ([0-9a-f]+)").FindStringSubmatch(stdout)
	require.NotNil(t, hint, stdout)

	stdout, stderr, err := runInvestigate(t, "--continue", hint[1])
	require.Error(t, err, "nothing was fixed yet")
	require.Contains(t, stdout, "Outcome: paused", "it can be resumed again")
	require.Contains(t, stderr, "devin never finished a turn")

	standInDevin(t)
	stdout, stderr, err = runInvestigate(t, "--continue", hint[1])

	require.NoError(t, err, stderr)
	require.Contains(t, stdout, "Outcome: quorum")
	require.Contains(t, stdout, "somebody was here")
	require.NotContains(t, stderr, "never finished a turn", "it has now")
	require.NoDirExists(t, filepath.Join(repo, ".git", "entire-investigations", hint[1]))
}

func TestDevin_AFailedRunIsKeptInItsManifestOnly(t *testing.T) {
	repo := setupInvestigateRepo(t)
	saveConfigForDevin(t)
	standIn(t, "devin", "exit 1\n")

	_, _, err := runWithDevin(t)

	require.Error(t, err)
	left, err := filepath.Glob(filepath.Join(repo, ".git", "entire-investigations", "*", "state.json"))
	require.NoError(t, err)
	require.Empty(t, left, "nothing resumes a failed run, so its folder goes")
	store, err := investigate.NewLocalManifestStore(context.Background())
	require.NoError(t, err)
	manifests, err := store.List(context.Background())
	require.NoError(t, err)
	require.Len(t, manifests, 1)
	require.Contains(t, manifests[0].FindingsContent, "why is it slow")
}

func TestDevin_NamedWhenItHadNoPartInAQuorum(t *testing.T) {
	setupInvestigateRepo(t)
	saveConfigForDevin(t)
	standIn(t, "devin", "exit 1\n")
	standIn(t, "claude", writesFindings+approves)

	stdout, stderr, err := runWithDevin(t, "--agents", "claude-code,devin", "--quorum", "1")

	require.NoError(t, err, stderr)
	require.Contains(t, stdout, "Outcome: quorum")
	require.Contains(t, stdout, "investigate fix")
	require.Contains(t, stderr, "devin never finished a turn: exit error: status 1")
	require.NotContains(t, stderr, "Investigation failed")
	require.NotContains(t, stderr, "claude-code never")
}

func TestFix_RefusesAFailedRun(t *testing.T) {
	setupInvestigateRepo(t)
	saveConfigForDevin(t)
	standIn(t, "devin", "exit 1\n")
	_, _, err := runWithDevin(t)
	require.Error(t, err)
	store, err := investigate.NewLocalManifestStore(context.Background())
	require.NoError(t, err)

	err = investigate.RunFix(context.Background(), investigate.FixInput{}, investigate.FixDeps{
		ManifestStore: store,
		Launch:        func(context.Context, string, string) error { t.Error("an agent was started"); return nil },
	})

	require.ErrorContains(t, err, "has no findings to apply")
}

func TestDevin_PermissionModeReachesDevin(t *testing.T) {
	setupInvestigateRepo(t)
	saveConfigForDevin(t)
	record := standInDevin(t)

	_, stderr, err := runWithDevin(t, "--devin-permission-mode", "dangerous")

	require.NoError(t, err, stderr)
	require.Equal(t, "[--permission-mode][dangerous][-p]", readFile(t, record, "args"))
	require.NotContains(t, stderr, "can't write findings")
}

// Devin fails twice, which pauses the run. The command that the run prints has
// to resume it with the permissions it had.
func TestDevin_PrintedResumeCommandKeepsThePermissionMode(t *testing.T) {
	setupInvestigateRepo(t)
	saveConfigForDevin(t)
	standIn(t, "devin", "exit 1\n")
	stdout, _, err := runWithDevin(t, "--max-turns", "2", "--devin-permission-mode", "accept-edits")
	require.Error(t, err)
	printed := regexp.MustCompile("`entire investigate (--continue [^`]+)`").FindStringSubmatch(stdout)
	require.NotNil(t, printed, stdout)

	list, _, err := runInvestigate(t, "--findings")
	require.NoError(t, err)
	require.Contains(t, list, "if it was started with --devin-permission-mode, add that again")

	record := standInDevin(t)
	_, stderr, err := runInvestigate(t, strings.Fields(printed[1])...)

	require.NoError(t, err, stderr)
	require.Equal(t, "[--permission-mode][accept-edits][-p]", readFile(t, record, "args"))
}

func TestDevin_RejectsUnknownPermissionMode(t *testing.T) {
	setupInvestigateRepo(t)
	saveConfigForDevin(t)
	record := standInDevin(t)

	_, _, err := runWithDevin(t, "--devin-permission-mode", "autonomous")

	require.ErrorContains(t, err, "must be one of normal, accept-edits, smart, dangerous")
	require.NoFileExists(t, filepath.Join(record, "args"), "devin must not start")
}

func TestDevin_OtherAgentsRunsSayNothingAboutDevin(t *testing.T) {
	setupInvestigateRepo(t)
	saveConfigForDevin(t)
	deps := newTestDeps(t, []types.AgentName{"claude-code"}, []string{"claude-code"})
	_, deps.LoopRun = captureLoopRun()
	var errOut bytes.Buffer
	cmd := investigate.NewCommand(deps)
	cmd.SetArgs([]string{"--agents", "claude-code", seedArg(t, "topic")})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&errOut)

	require.NoError(t, cmd.ExecuteContext(context.Background()))
	require.NotContains(t, errOut.String(), "Devin")
}

func saveConfigForDevin(t *testing.T) {
	t.Helper()
	require.NoError(t, config.Save(context.Background(), &config.Config{Agents: []string{"claude-code", "devin"}}))
}

func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)
	return string(data)
}
