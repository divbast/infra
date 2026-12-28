// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package repotest_test

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// tofuWorkflows are the workflows that run tofu with the org-admin App
// token.
var tofuWorkflows = []string{"plan.yml", "apply.yml", "drift.yml"}

// dir is where the workflows live. Every problem names a workflow by it,
// so that each message reads as test/workflows.sh, which this replaced,
// printed it.
const dir = ".github/workflows/"

// installArgs is what each tofu workflow's mise step installs, and what
// that is: only what the job runs, since every other tool in mise.toml
// would be one more download executing next to the admin token.
var installArgs = map[string]struct{ args, what string }{
	"plan.yml":  {"aqua:opentofu/opentofu", "tofu"},
	"apply.yml": {"aqua:opentofu/opentofu core:go", "tofu and Go"},
	"drift.yml": {"aqua:opentofu/opentofu core:go", "tofu and Go"},
}

// workflowCheck is one property of the workflows that no linter checks,
// each a way the tofu jobs could quietly do the wrong thing.
type workflowCheck struct {
	name    string
	check   func(workflows map[string]string) []string
	mutants []workflowMutant
}

// workflowMutant changes the workflows to break the property its check
// holds, and names the problem the check must then return. from must be in
// file, or expr must match in it, so that a mutant never quietly equals the
// original.
type workflowMutant struct {
	name, file string
	from, to   string
	expr       string // a regular expression to replace with to, instead of from
	remove     bool   // the file, instead
	want       string // in one of the problems
}

// fakeSHA stands in for a commit a mutant pins.
const fakeSHA = "0123456789abcdef0123456789abcdef01234567"

var workflowChecks = []workflowCheck{
	{
		name:  "every expected workflow exists",
		check: expectedWorkflowsExist,
		mutants: []workflowMutant{
			{name: "drift.yml removed", file: "drift.yml", remove: true, want: dir + "drift.yml is missing"},
		},
	},
	{
		// An empty token makes the provider fall back to gh's token or to
		// anonymous access without an error
		// (integrations/terraform-provider-github#3562).
		name:  "an empty-token guard comes before the first tofu init",
		check: emptyTokenGuarded,
		mutants: []workflowMutant{
			{
				name: "apply.yml without the guard", file: "apply.yml",
				from: `run: ': "${GITHUB_TOKEN:?the App token is empty}"'`, to: "run: 'true'",
				want: dir + "apply.yml: no empty-token guard before the first tofu init",
			},
			{
				name: "drift.yml initialising before the guard", file: "drift.yml",
				from: "      - name: Refuse an empty token\n", to: "      - run: tofu init -input=false\n      - name: Refuse an empty token\n",
				want: dir + "drift.yml: no empty-token guard before the first tofu init",
			},
			{
				name: "plan.yml without tofu init", file: "plan.yml",
				from: "run: tofu init -input=false -lockfile=readonly", to: "run: tofu version",
				want: dir + "plan.yml: runs no tofu init",
			},
		},
	},
	// B2 has no locking, so every tofu run queues on one group.
	{
		name:  "every tofu job is in concurrency group tofu",
		check: tofuConcurrency("group", "tofu", "not in concurrency group tofu"),
		mutants: []workflowMutant{
			{
				name: "drift.yml in its own group", file: "drift.yml", from: "      group: tofu\n", to: "      group: tofu-drift\n",
				want: dir + "drift.yml: not in concurrency group tofu",
			},
			{
				name: "drift.yml with no job that runs tofu", file: "drift.yml",
				expr: `(?s)\n  drift:\n.*`, to: "\n  drift:\n    uses: divbast/ci/.github/workflows/lint.yml@" + fakeSHA + " # v1.12.0\n",
				want: dir + "drift.yml: no job runs tofu",
			},
		},
	},
	{
		name:  "every tofu job's concurrency queues",
		check: tofuConcurrency("queue", "max", "concurrency does not queue"),
		mutants: []workflowMutant{
			{
				name: "apply.yml replacing its pending run", file: "apply.yml", from: "      queue: max\n", to: "      queue: single\n",
				want: dir + "apply.yml: concurrency does not queue",
			},
		},
	},
	{
		name:  "no newer run cancels a tofu job, such as an apply",
		check: tofuConcurrency("cancel-in-progress", "false", "a newer run could cancel an apply"),
		mutants: []workflowMutant{
			{
				name: "plan.yml cancelling", file: "plan.yml", from: "      cancel-in-progress: false\n", to: "      cancel-in-progress: true\n",
				want: dir + "plan.yml: a newer run could cancel an apply",
			},
		},
	},
	// A skipped job reports success, even as a required check, so a fork's
	// PR must fail the plan job rather than skip it.
	{
		name:  "the plan job has no job-level if",
		check: planJobHasNoIf,
		mutants: []workflowMutant{
			{
				name: "plan.yml skipping a fork's PR", file: "plan.yml",
				from: "  plan:\n    name: plan\n", to: "  plan:\n    name: plan\n    if: github.event.pull_request.head.repo.full_name == github.repository\n",
				want: dir + "plan.yml: the plan job has a job-level if, which skips (and so passes) on a fork's PR",
			},
			{
				name: "plan.yml without a plan job", file: "plan.yml", from: "  plan:\n    name: plan\n", to: "  planning:\n    name: plan\n",
				want: dir + "plan.yml: no plan job",
			},
		},
	},
	{
		name:  "a step fails a fork's pull request",
		check: planRefusesForks,
		mutants: []workflowMutant{
			{
				name: "plan.yml without the step", file: "plan.yml", from: "- name: Refuse a fork's pull request", to: "- name: Read the head repository",
				want: dir + "plan.yml: no step failing a fork's pull request",
			},
		},
	},
	{
		name:  "the jobs holding the admin token install only what they run",
		check: installOnlyWhatTheyRun,
		mutants: []workflowMutant{
			{
				name: "apply.yml installing one more", file: "apply.yml",
				from: "install_args: " + installArgs["apply.yml"].args + "\n", to: "install_args: " + installArgs["apply.yml"].args + " aqua:casey/just\n",
				want: dir + "apply.yml: mise-action installs more than tofu and Go",
			},
			{
				name: "drift.yml installing everything", file: "drift.yml",
				from: "          install_args: " + installArgs["drift.yml"].args + "\n", to: "",
				want: dir + "drift.yml: mise-action installs more than tofu and Go",
			},
			{
				name: "plan.yml without its mise step", file: "plan.yml",
				// Both tries: each starts at its uses: line, with the comment between.
				expr: `      - uses: jdx/mise-action@[0-9a-f]{40} # v\S+\n(?:(?:      - uses: jdx/mise-action@\S+ # v\S+|        .*|      #.*)\n)+`,
				want: dir + "plan.yml: no mise-action step",
			},
		},
	},
	{
		// The three mise steps hold the admin token: an unpinned mise would
		// be whichever release was newest when the step ran (IN-7).
		name:  "every mise step installs the mise the workflow pins",
		check: miseVersionPinned,
		mutants: []workflowMutant{
			{
				name: "apply.yml without the step's version", file: "apply.yml",
				from: "          version: ${{ env.MISE_VERSION }}\n", to: "",
				want: dir + "apply.yml: mise-action does not install version ${{ env.MISE_VERSION }}",
			},
			{
				name: "plan.yml pinning a literal that Renovate cannot move", file: "plan.yml",
				from: "          version: ${{ env.MISE_VERSION }}\n", to: "          version: 2026.11.7\n",
				want: dir + "plan.yml: mise-action does not install version ${{ env.MISE_VERSION }}",
			},
			{
				name: "drift.yml without MISE_VERSION", file: "drift.yml",
				expr: `(?m)^  MISE_VERSION: .*\n`, to: "",
				want: dir + "drift.yml: no top-level env MISE_VERSION",
			},
			{
				name: "apply.yml without the Renovate marker", file: "apply.yml",
				from: "  # renovate: datasource=github-releases depName=jdx/mise\n", to: "",
				want: dir + "apply.yml: MISE_VERSION lacks the renovate marker for jdx/mise",
			},
			{
				name: "plan.yml with a MISE_VERSION that is not a release", file: "plan.yml",
				expr: `(?m)^  MISE_VERSION: .*\n`, to: "  MISE_VERSION: latest\n",
				want: dir + "plan.yml: MISE_VERSION is not an exact release",
			},
		},
	},
	{
		name:  "the jobs holding the admin token never install beyond their mise step",
		check: autoInstallOff,
		mutants: []workflowMutant{
			{
				name: "apply.yml with auto-install on", file: "apply.yml", from: "      MISE_AUTO_INSTALL: \"false\"\n", to: "",
				want: dir + `apply.yml: job apply sets no MISE_AUTO_INSTALL: "false" in its env`,
			},
			{
				name: "plan.yml turning it back on in a step", file: "plan.yml",
				from: "        run: tofu init -input=false -lockfile=readonly", to: "          MISE_AUTO_INSTALL: \"true\"\n        run: tofu init -input=false -lockfile=readonly",
				want: dir + `plan.yml: sets MISE_AUTO_INSTALL to "true"`,
			},
		},
	},
	// Secrets reach only the steps that use them, never every step.
	{
		name:  "no credentials in job-level env",
		check: noJobLevelCredentials,
		mutants: []workflowMutant{
			{
				name: "plan.yml giving every step the passphrase", file: "plan.yml",
				from: "      TF_IN_AUTOMATION: 'true'\n", to: "      TF_IN_AUTOMATION: 'true'\n      TF_VAR_state_passphrase: ${{ secrets.STATE_PASSPHRASE }}\n",
				want: dir + "plan.yml: credentials in job-level env are visible to every step",
			},
			{
				name: "apply.yml giving every step the B2 key", file: "apply.yml",
				from: "      TF_IN_AUTOMATION: 'true'\n", to: "      TF_IN_AUTOMATION: 'true'\n      AWS_SECRET_ACCESS_KEY: ${{ secrets.B2_APPLICATION_KEY }}\n",
				want: dir + "apply.yml: credentials in job-level env are visible to every step",
			},
			{
				name: "drift.yml giving the whole workflow the passphrase", file: "drift.yml",
				// Anchored on the marker line, not the pin's value, which Renovate moves.
				from: "  # renovate: datasource=github-releases depName=jdx/mise\n", to: "  TF_VAR_state_passphrase: ${{ secrets.STATE_PASSPHRASE }}\n  # renovate: datasource=github-releases depName=jdx/mise\n",
				want: dir + "drift.yml: credentials in workflow-level env are visible to every step",
			},
		},
	},
	// tofu show -json prints sensitive values in full; the repo is public.
	{
		name:  "tofu show -json goes only straight into a filter printing addresses",
		check: planJSONFiltered,
		mutants: []workflowMutant{
			{
				name: "plan.yml summarising the JSON plan", file: "plan.yml", from: "tofu show -no-color tfplan", to: "tofu show -json tfplan",
				want: "tofu show -json not piped straight into .bin/infra-checks printing only addresses: tofu show -json tfplan (" + dir + "plan.yml:",
			},
			{
				name: "drift.yml keeping a copy", file: "drift.yml", from: "tofu show -json tfplan | ", to: "tofu show -json tfplan | tee plan.json | ",
				want: "tofu show -json not piped straight into .bin/infra-checks printing only addresses: run: tofu show -json tfplan | tee plan.json |",
			},
			{
				name: "drift.yml filtering with jq", file: "drift.yml", from: "| .bin/infra-checks", to: "| jq -e '.checks'",
				want: "tofu show -json not piped straight into .bin/infra-checks printing only addresses: run: tofu show -json tfplan | jq",
			},
			{
				name: "drift.yml printing the plan when a check fails", file: "drift.yml",
				from: "| .bin/infra-checks", to: "| .bin/infra-checks || tofu show -json tfplan",
				want: "tofu show -json not piped straight into .bin/infra-checks printing only addresses: run: tofu show -json tfplan | .bin/infra-checks ||",
			},
		},
	},
	// What the provider cannot manage is set after each apply; a repo
	// created by that apply would otherwise not exist yet.
	{
		name:  "the settings outside the provider are set after tofu apply",
		check: settingsAfterApply,
		mutants: []workflowMutant{
			{
				name: "apply.yml applying nothing", file: "apply.yml", from: "run: tofu apply -input=false tfplan", to: "run: tofu show -no-color tfplan",
				want: dir + "apply.yml: .bin/infra-settings does not run after tofu apply",
			},
			{
				name: "apply.yml setting them before the apply", file: "apply.yml",
				from: "      - name: Apply\n", to: "      - run: .bin/infra-settings\n      - name: Apply\n",
				want: dir + "apply.yml: .bin/infra-settings does not run after tofu apply",
			},
			{
				name: "apply.yml running a binary it did not build", file: "apply.yml",
				from: "run: go build -o .bin/ ./cmd/infra-settings", to: "run: 'true'",
				want: dir + "apply.yml: .bin/infra-settings is not built from ./cmd/infra-settings before it runs",
			},
		},
	},
	// Nothing checks a process substitution's exit status: a failing tofu
	// there leaves its output empty, and the step carries on with none.
	{
		name:  "no tofu runs inside a process substitution",
		check: noTofuProcessSubstitution,
		mutants: []workflowMutant{
			{
				name: "apply.yml reading the apply's output", file: "apply.yml",
				from: "run: tofu apply -input=false tfplan", to: "run: cat <(tofu apply -input=false tfplan)",
				want: "tofu runs inside a process substitution, where its failure goes unnoticed (" + dir + "apply.yml:",
			},
		},
	},
	// modules/checks reads the settings back, and a failed check is only a
	// warning in a plan: the drift run must turn one red.
	{
		name:  "a failed check fails the drift run",
		check: failedCheckFailsDrift,
		mutants: []workflowMutant{
			{
				name: "drift.yml ignoring the filter", file: "drift.yml", from: "| .bin/infra-checks", to: "| .bin/infra-checks || true",
				want: dir + "drift.yml: a failed check does not fail the drift run",
			},
			{
				name: "drift.yml running a filter it did not build", file: "drift.yml",
				from: "run: go build -o .bin/ ./cmd/infra-checks", to: "run: 'true'",
				want: dir + "drift.yml: .bin/infra-checks is not built from ./cmd/infra-checks before it runs",
			},
			{
				name: "drift.yml carrying on", file: "drift.yml",
				from: "      - name: Fail on any failed check\n", to: "      - name: Fail on any failed check\n        continue-on-error: true\n",
				want: dir + "drift.yml: the step that fails on a failed check carries on",
			},
		},
	},
	// These override the provider's owner or token (#3576, and the
	// documented GITHUB_OWNER bug).
	{
		name:  "no workflow overrides the provider's owner or auth",
		check: noProviderOverrides,
		mutants: []workflowMutant{
			{
				name: "apply.yml naming the owner", file: "apply.yml",
				from: "          GITHUB_TOKEN: ${{ steps.token.outputs.token }}\n", to: "          GITHUB_TOKEN: ${{ steps.token.outputs.token }}\n          GITHUB_OWNER: divbast\n",
				want: "a workflow sets a variable that overrides the provider's owner or auth (" + dir + "apply.yml:",
			},
		},
	},
	// GitHub writes a deployment for every run of a job that names an
	// environment, unless it says deployment: false, and the environment's
	// secrets and branch policy hold either way. A plan on every push and a
	// daily drift run would bury the applies in that history.
	{
		name:  "only the apply job records a deployment",
		check: onlyApplyDeploys,
		mutants: []workflowMutant{
			{
				name: "plan.yml recording one", file: "plan.yml",
				from: "    environment:\n      name: plan\n      deployment: false\n", to: "    environment: plan\n",
				want: dir + "plan.yml: job plan records a deployment on every run",
			},
			{
				name: "drift.yml recording one", file: "drift.yml",
				from: "      deployment: false\n", to: "      deployment: true\n",
				want: dir + "drift.yml: job drift records a deployment on every run",
			},
			{
				name: "apply.yml recording none", file: "apply.yml",
				from: "    environment: apply\n", to: "    environment:\n      name: apply\n      deployment: false\n",
				want: dir + "apply.yml: job apply records no deployment",
			},
			{
				name: "drift.yml in another environment", file: "drift.yml",
				from: "      name: apply\n", to: "      name: plan\n",
				want: dir + "drift.yml: job drift is in environment plan, not apply",
			},
		},
	},
	// Two merges close together queue on the tofu group, and the older
	// run, going second, would put the org back to the older config.
	{
		name:  "the apply job checks out main",
		check: applyChecksOutMain,
		mutants: []workflowMutant{
			{
				name: "apply.yml checking out the pushed commit", file: "apply.yml",
				from: "          ref: main\n", to: "",
				want: dir + "apply.yml: the apply job checks out the commit that triggered it, not main",
			},
			{
				name: "apply.yml checking out the run's SHA", file: "apply.yml",
				from: "          ref: main\n", to: "          ref: ${{ github.sha }}\n",
				want: dir + "apply.yml: the apply job checks out the commit that triggered it, not main",
			},
			{
				name: "apply.yml checking out nothing", file: "apply.yml",
				expr: `      - uses: actions/checkout@[0-9a-f]{40} # v\S+\n`, to: "      - name: No checkout\n",
				want: dir + "apply.yml: the apply job checks out nothing",
			},
		},
	},
	// A skipped required check counts as passing, so the aggregator always
	// runs.
	{
		name:  "the required job runs always()",
		check: requiredRunsAlways,
		mutants: []workflowMutant{
			{
				name: "ci.yml's required job skipping", file: "ci.yml", from: "    if: always()\n", to: "",
				want: dir + "ci.yml: the required job does not run always()",
			},
			{
				name: "ci.yml without a required job", file: "ci.yml", from: "  required:\n", to: "  aggregate:\n",
				want: dir + "ci.yml: no required job",
			},
		},
	},
}

// miseMoves are the releases a Renovate bump of MISE_VERSION may land on.
// Every check and mutant must hold for each, so that a test anchored on the
// pin's current value fails here, at the PR that adds it, and not at the PR
// Renovate opens next.
var miseMoves = []string{"2026.11.8", "2026.12.0"}

// moveMise returns workflows with every MISE_VERSION set to version.
func moveMise(workflows map[string]string, version string) map[string]string {
	moved := maps.Clone(workflows)
	re := regexp.MustCompile(`(?m)^( {2}MISE_VERSION: ).*$`)
	for f, text := range moved {
		moved[f] = re.ReplaceAllString(text, "${1}"+version)
	}
	return moved
}

// TestWorkflowProperties runs each check over the workflows as they are,
// then over each of its mutants, whose own problem it must return. It does
// so again after Renovate's bump of the mise pin, which moves nothing a
// check or mutant may depend on.
func TestWorkflowProperties(t *testing.T) {
	t.Parallel()
	committed := readWorkflows(t)
	t.Run("as committed", func(t *testing.T) {
		t.Parallel()
		checkWorkflows(t, committed)
	})
	for _, v := range miseMoves {
		t.Run("mise moved to "+v, func(t *testing.T) {
			t.Parallel()
			if !strings.Contains(committed["drift.yml"], "  MISE_VERSION: ") {
				t.Fatal("no pin to move")
			}
			checkWorkflows(t, moveMise(committed, v))
		})
	}
}

func checkWorkflows(t *testing.T, workflows map[string]string) {
	t.Helper()
	for _, c := range workflowChecks {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for _, p := range c.check(workflows) {
				t.Error(p)
			}
			if len(c.mutants) == 0 {
				t.Fatal("no mutant shows this check can fail")
			}
			for _, m := range c.mutants {
				t.Run(m.name, func(t *testing.T) {
					t.Parallel()
					if m.want == "" {
						t.Fatal("the mutant names no problem the check must return")
					}
					mutant := maps.Clone(workflows)
					var err error
					switch {
					case m.remove:
						delete(mutant, m.file)
					case m.expr != "":
						mutant[m.file], err = replaceRE(workflows[m.file], m.expr, m.to)
					default:
						mutant[m.file], err = replace(workflows[m.file], m.from, m.to)
					}
					if err != nil {
						t.Fatalf("%s: %v", m.file, err)
					}
					wantProblem(t, c.check(mutant), m.want)
				})
			}
		})
	}
}

func expectedWorkflowsExist(workflows map[string]string) []string {
	var problems []string
	for _, f := range []string{"ci.yml", "plan.yml", "apply.yml", "drift.yml", "renovate.yml"} {
		if _, ok := workflows[f]; !ok {
			problems = append(problems, dir+f+" is missing")
		}
	}
	return problems
}

// firstLine returns the number of the first line holding s, or 0.
func firstLine(lines []line, s string) int {
	if i := slices.IndexFunc(lines, func(l line) bool { return strings.Contains(l.text, s) }); i >= 0 {
		return lines[i].n
	}
	return 0
}

func emptyTokenGuarded(workflows map[string]string) []string {
	var problems []string
	for _, f := range present(workflows, tofuWorkflows) {
		lines := linesOf(workflows[f])
		guard, init := firstLine(lines, "GITHUB_TOKEN:?"), firstLine(lines, "tofu init")
		switch {
		case init == 0:
			problems = append(problems, dir+f+": runs no tofu init")
		case guard == 0 || guard > init:
			problems = append(problems, dir+f+": no empty-token guard before the first tofu init")
		}
	}
	return problems
}

// present returns the files of names that workflows holds: a missing one
// is expectedWorkflowsExist's to report.
func present(workflows map[string]string, names []string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(f string) bool {
		_, ok := workflows[f]
		return !ok
	})
}

// tofuRun matches a line that runs tofu.
var tofuRun = regexp.MustCompile(`(^|[\s;|&(])tofu (init|plan|apply|show|output)\b`)

// tofuJobs returns each job of a workflow that runs tofu, by name.
func tofuJobs(workflow string) map[string][]line {
	jobs := jobsOf(linesOf(workflow))
	maps.DeleteFunc(jobs, func(_ string, job []line) bool {
		return !slices.ContainsFunc(job, func(l line) bool { return tofuRun.MatchString(l.text) })
	})
	return jobs
}

// tofuConcurrency returns a check that every job running tofu sets key to
// want in its own concurrency, and says problem of each that does not.
func tofuConcurrency(key, want, problem string) func(map[string]string) []string {
	return func(workflows map[string]string) []string {
		var problems []string
		for _, f := range present(workflows, tofuWorkflows) {
			jobs := tofuJobs(workflows[f])
			if len(jobs) == 0 {
				problems = append(problems, dir+f+": no job runs tofu")
			}
			for _, name := range slices.Sorted(maps.Keys(jobs)) {
				if got, ok := block(jobs[name], 4, "concurrency")[key]; !ok || got != want {
					problems = append(problems, dir+f+": "+problem+" (job "+name+" sets no concurrency "+key+": "+want+")")
				}
			}
		}
		return problems
	}
}

func planJobHasNoIf(workflows map[string]string) []string {
	job, ok := jobsOf(linesOf(workflows["plan.yml"]))["plan"]
	if !ok {
		return []string{dir + "plan.yml: no plan job"}
	}
	if _, ok := field(job, 4, "if"); ok {
		return []string{dir + "plan.yml: the plan job has a job-level if, which skips (and so passes) on a fork's PR"}
	}
	return nil
}

func planRefusesForks(workflows map[string]string) []string {
	for _, step := range steps(jobsOf(linesOf(workflows["plan.yml"]))["plan"]) {
		if name, _ := stepField(step, "name"); name == "Refuse a fork's pull request" {
			return nil
		}
	}
	return []string{dir + "plan.yml: no step failing a fork's pull request"}
}

// usesMise reports whether l is a step's uses: line for jdx/mise-action.
func usesMise(l line) bool {
	return strings.HasPrefix(strings.TrimPrefix(strings.TrimSpace(l.text), "- "), "uses: jdx/mise-action@")
}

func installOnlyWhatTheyRun(workflows map[string]string) []string {
	var problems []string
	for _, f := range present(workflows, tofuWorkflows) {
		found := false
		for _, job := range jobsOf(linesOf(workflows[f])) {
			for _, step := range steps(job) {
				if !slices.ContainsFunc(step, usesMise) {
					continue
				}
				found = true
				want := installArgs[f]
				if args := block(step, indent(step[0].text)+2, "with")["install_args"]; args != want.args {
					problems = append(problems, dir+f+": mise-action installs more than "+want.what+": install_args "+
						strconv.Quote(args)+" at line "+strconv.Itoa(step[0].n)+", not "+strconv.Quote(want.args))
				}
			}
		}
		if !found {
			problems = append(problems, dir+f+": no mise-action step")
		}
	}
	return problems
}

// miseMarker is the comment Renovate's custom manager reads, which must
// directly precede MISE_VERSION. It copies the regex shape of the mise
// manager in the shared preset's default.json in divbast/renovate-config,
// so a change there must be made here too. That repository's CLAUDE.md
// lists every copy.
const miseMarker = "# renovate: datasource=github-releases depName=jdx/mise"

// miseRelease is an exact mise release, calendar-versioned.
var miseRelease = regexp.MustCompile(`^\d{4}\.\d+\.\d+$`)

// miseVersionPinned wants each tofu workflow to set MISE_VERSION to an exact
// release under the renovate marker, in its top-level env, and every mise
// step in it to install that version.
func miseVersionPinned(workflows map[string]string) []string {
	var problems []string
	for _, f := range present(workflows, tofuWorkflows) {
		raw := strings.Split(workflows[f], "\n")
		at := slices.IndexFunc(raw, func(l string) bool { return strings.HasPrefix(l, "  MISE_VERSION:") })
		switch {
		case at < 0:
			problems = append(problems, dir+f+": no top-level env MISE_VERSION")
		default:
			if strings.TrimSpace(raw[at-1]) != miseMarker {
				problems = append(problems, dir+f+": MISE_VERSION lacks the renovate marker for jdx/mise")
			}
			if !miseRelease.MatchString(strings.TrimSpace(strings.TrimPrefix(raw[at], "  MISE_VERSION:"))) {
				problems = append(problems, dir+f+": MISE_VERSION is not an exact release")
			}
		}
		for _, job := range jobsOf(linesOf(workflows[f])) {
			for _, step := range steps(job) {
				if !slices.ContainsFunc(step, usesMise) {
					continue
				}
				if v := block(step, indent(step[0].text)+2, "with")["version"]; v != "${{ env.MISE_VERSION }}" {
					problems = append(problems, dir+f+": mise-action does not install version ${{ env.MISE_VERSION }}: version "+
						strconv.Quote(v)+" at line "+strconv.Itoa(step[0].n))
				}
			}
		}
	}
	return problems
}

// autoInstallOff wants every tofu job with a mise step to set
// MISE_AUTO_INSTALL to false in its env, and nothing in it to set it to
// anything else.
func autoInstallOff(workflows map[string]string) []string {
	var problems []string
	for _, f := range present(workflows, tofuWorkflows) {
		jobs := jobsOf(linesOf(workflows[f]))
		for _, name := range slices.Sorted(maps.Keys(jobs)) {
			job := jobs[name]
			if !slices.ContainsFunc(job, usesMise) {
				continue
			}
			if block(job, 4, "env")["MISE_AUTO_INSTALL"] != "false" {
				problems = append(problems, dir+f+": job "+name+` sets no MISE_AUTO_INSTALL: "false" in its env`)
			}
			for _, l := range job {
				if v, ok := strings.CutPrefix(strings.TrimSpace(l.text), "MISE_AUTO_INSTALL:"); ok && unquote(v) != "false" {
					problems = append(problems, dir+f+": sets MISE_AUTO_INSTALL to "+strings.TrimSpace(v)+" at line "+strconv.Itoa(l.n))
				}
			}
		}
	}
	return problems
}

// credential matches a credential set for a whole workflow, two columns
// in, or for a whole job, six.
var credential = regexp.MustCompile(`^( {2}| {6})(AWS_ACCESS_KEY_ID|AWS_SECRET_ACCESS_KEY|TF_VAR_[a-z_]+):`)

func noJobLevelCredentials(workflows map[string]string) []string {
	var problems []string
	for _, f := range present(workflows, tofuWorkflows) {
		for _, l := range linesOf(workflows[f]) {
			if credential.MatchString(l.text) {
				level := "job"
				if indent(l.text) == 2 {
					level = "workflow"
				}
				problems = append(problems, dir+f+": credentials in "+level+"-level env are visible to every step (line "+strconv.Itoa(l.n)+")")
			}
		}
	}
	return problems
}

// filteredPlanJSON is the one way tofu show -json may run: piped straight
// into infra-checks, which decodes only the checks' addresses and statuses
// and prints only addresses, and into nothing after it.
var filteredPlanJSON = regexp.MustCompile(`^(?:run:\s+)?tofu show -json\s+[^\s|;&<>]+\s*\|\s*\.bin/infra-checks$`)

func planJSONFiltered(workflows map[string]string) []string {
	var problems []string
	for _, f := range slices.Sorted(maps.Keys(workflows)) {
		for _, l := range linesOf(workflows[f]) {
			if strings.Contains(l.text, "tofu show -json") && !filteredPlanJSON.MatchString(strings.TrimSpace(l.text)) {
				problems = append(problems, "tofu show -json not piped straight into .bin/infra-checks printing only addresses: "+
					strings.TrimSpace(l.text)+" ("+dir+f+":"+strconv.Itoa(l.n)+")")
			}
		}
	}
	return problems
}

func settingsAfterApply(workflows map[string]string) []string {
	lines := linesOf(workflows["apply.yml"])
	built := firstLine(lines, "go build -o .bin/ ./cmd/infra-settings")
	applied, set := firstLine(lines, "run: tofu apply"), firstLine(lines, ".bin/infra-settings")
	switch {
	case applied == 0 || set == 0 || set < applied:
		return []string{dir + "apply.yml: .bin/infra-settings does not run after tofu apply"}
	case built == 0 || built > set:
		return []string{dir + "apply.yml: .bin/infra-settings is not built from ./cmd/infra-settings before it runs"}
	}
	return nil
}

// substitution matches tofu run inside a process substitution.
var substitution = regexp.MustCompile(`<\(\s*tofu `)

func noTofuProcessSubstitution(workflows map[string]string) []string {
	var problems []string
	for _, f := range slices.Sorted(maps.Keys(workflows)) {
		for _, l := range linesOf(workflows[f]) {
			if substitution.MatchString(l.text) {
				problems = append(problems, "tofu runs inside a process substitution, where its failure goes unnoticed ("+
					dir+f+":"+strconv.Itoa(l.n)+")")
			}
		}
	}
	return problems
}

// failedCheckFailsDrift wants a drift.yml step piping the plan into
// infra-checks, whose own tests see it fail on a check that did not pass,
// built from this commit before it runs, and a step that does not carry on
// when it fails.
func failedCheckFailsDrift(workflows map[string]string) []string {
	lines := linesOf(workflows["drift.yml"])
	built := firstLine(lines, "go build -o .bin/ ./cmd/infra-checks")
	for _, job := range jobsOf(lines) {
		for _, step := range steps(job) {
			at := slices.IndexFunc(step, func(l line) bool { return filteredPlanJSON.MatchString(strings.TrimSpace(l.text)) })
			if at < 0 {
				continue
			}
			if v, ok := stepField(step, "continue-on-error"); ok && v != "false" {
				return []string{dir + "drift.yml: the step that fails on a failed check carries on (line " + strconv.Itoa(step[0].n) + ")"}
			}
			if built == 0 || built > step[at].n {
				return []string{dir + "drift.yml: .bin/infra-checks is not built from ./cmd/infra-checks before it runs"}
			}
			return nil
		}
	}
	return []string{dir + "drift.yml: a failed check does not fail the drift run"}
}

// override matches a variable that overrides the provider's owner or auth.
var override = regexp.MustCompile(`GITHUB_OWNER|GITHUB_ORGANIZATION|GITHUB_APP_`)

func noProviderOverrides(workflows map[string]string) []string {
	var problems []string
	for _, f := range slices.Sorted(maps.Keys(workflows)) {
		for _, l := range linesOf(workflows[f]) {
			if override.MatchString(l.text) {
				problems = append(problems, "a workflow sets a variable that overrides the provider's owner or auth ("+
					dir+f+":"+strconv.Itoa(l.n)+")")
			}
		}
	}
	return problems
}

// deployments is each tofu workflow's job, the environment it names, and
// whether a run of it is to record a deployment there.
var deployments = []struct {
	file, job, environment string
	deploys                bool
}{
	{"plan.yml", "plan", "plan", false},
	{"apply.yml", "apply", "apply", true},
	{"drift.yml", "drift", "apply", false},
}

// environmentOf returns the environment a job names, written either as a
// plain name or as a mapping, and whether its runs record a deployment:
// unless deployment is false, they do.
func environmentOf(job []line) (name string, deploys bool) {
	if v, ok := field(job, 4, "environment"); ok && v != "" {
		return v, true
	}
	env := block(job, 4, "environment")
	return env["name"], env["deployment"] != "false"
}

func onlyApplyDeploys(workflows map[string]string) []string {
	var problems []string
	for _, d := range deployments {
		if _, ok := workflows[d.file]; !ok {
			continue
		}
		job, ok := jobsOf(linesOf(workflows[d.file]))[d.job]
		if !ok {
			problems = append(problems, dir+d.file+": no "+d.job+" job")
			continue
		}
		name, deploys := environmentOf(job)
		switch {
		case name != d.environment:
			problems = append(problems, dir+d.file+": job "+d.job+" is in environment "+name+", not "+d.environment)
		case deploys && !d.deploys:
			problems = append(problems, dir+d.file+": job "+d.job+" records a deployment on every run; its environment needs deployment: false")
		case !deploys && d.deploys:
			problems = append(problems, dir+d.file+": job "+d.job+" records no deployment, and its runs are the deployment history")
		}
	}
	return problems
}

// usesCheckout reports whether l is a step's uses: line for
// actions/checkout.
func usesCheckout(l line) bool {
	return strings.HasPrefix(strings.TrimPrefix(strings.TrimSpace(l.text), "- "), "uses: actions/checkout@")
}

func applyChecksOutMain(workflows map[string]string) []string {
	for _, step := range steps(jobsOf(linesOf(workflows["apply.yml"]))["apply"]) {
		if !slices.ContainsFunc(step, usesCheckout) {
			continue
		}
		if block(step, indent(step[0].text)+2, "with")["ref"] != "main" {
			return []string{dir + "apply.yml: the apply job checks out the commit that triggered it, not main (line " + strconv.Itoa(step[0].n) + ")"}
		}
		return nil
	}
	return []string{dir + "apply.yml: the apply job checks out nothing"}
}

func requiredRunsAlways(workflows map[string]string) []string {
	job, ok := jobsOf(linesOf(workflows["ci.yml"]))["required"]
	if !ok {
		return []string{dir + "ci.yml: no required job"}
	}
	if v, _ := field(job, 4, "if"); v != "always()" {
		return []string{dir + "ci.yml: the required job does not run always()"}
	}
	return nil
}
