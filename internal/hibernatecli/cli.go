// cli.go builds the `lym hibernate` cobra command with its request, cancel and status verbs.

package hibernatecli

import (
	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hibernateconfig"
	"github.com/Knatte18/loomyard/internal/hibernateengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
)

// resumeOnWakeFlag is the `hibernate request` flag that chooses, for one request, whether its wake lifts the hub pause.
const resumeOnWakeFlag = "resume-on-wake"

// resumeOnWakeName is the full name of the key that flag overrides for one request.
var resumeOnWakeName = configengine.KeyName("hibernate", "resume_on_wake")

// Command returns the cobra command for `lym hibernate`: the bare group and its request, cancel and status verbs.
func Command() *cobra.Command {
	hibernate := &cobra.Command{
		Use:   "hibernate",
		Short: "queue a hibernate of the machine that runs once every session in the hub is paused",
		Long: `hibernate asks lym itself to hibernate the machine once every session in the hub
is safely paused, so no LLM session runs the hibernate and none is cut mid-call.
request records the request, which the prime's dobby carries out, cancel
withdraws it and status shows it. Linux only.`,
		RunE: clihelp.GroupRunE,
	}
	hibernate.AddCommand(requestCmd(), cancelCmd(), statusCmd())
	return hibernate
}

// runVerb resolves the hub from the command's cwd and runs one verb against it.
// It prints what run returns under key in the standard envelope, or the refusal.
func runVerb(cmd *cobra.Command, key string, run func(*lymcwd.Location, hibernateengine.Deps) (any, error)) error {
	ctx := cmd.Context()
	out := cmd.OutOrStdout()
	fail := func(err error) error {
		clihelp.SetExit(ctx, output.Err(out, err.Error()))
		return nil
	}
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return fail(err)
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return fail(err)
	}
	deps, err := hubDeps(location)
	if err != nil {
		return fail(err)
	}
	result, err := run(location, deps)
	if err != nil {
		return fail(err)
	}
	clihelp.SetExit(ctx, output.Ok(out, map[string]any{key: result}))
	return nil
}

// requestCmd returns the `hibernate request` verb.
func requestCmd() *cobra.Command {
	var (
		after    string
		afterAll bool
		resume   bool
	)
	cmd := &cobra.Command{
		Use:         "request",
		Short:       "queue a hibernate that the prime's dobby carries out",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to put the machine to sleep when work is done, without cutting any session off mid-step.

Records the hub's one hibernate request and returns. The prime's dobby
takes it up: it waits for the trigger, pauses the hub, confirms every session
paused, hibernates the machine, and on wake reconciles the hub with origin. It
posts creel mail to the orch when it is done or failed, and also when it cannot
read the run it waits for, after which it goes on waiting. A prime's dobby that
is down takes it up once started; the envelope says whether it runs, and else
names "lym beam start root".

The wake lifts the request's pause only when ` + resumeOnWakeName + ` is
on or --resume-on-wake is given; --resume-on-wake=false keeps the pause for this
request whatever the config holds. A kept pause stands until "lym tender resume"
or "lym hibernate cancel" lifts it, and a new request is refused meanwhile.

With no trigger flag the trigger holds at once; --after and --after-all are
exclusive. Only the orch or an external caller may request; an agent asks its
parent session.

Example:
  lym hibernate request
  lym hibernate request --after my-task
  lym hibernate request --resume-on-wake`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runVerb(cmd, "request", func(location *lymcwd.Location, deps hibernateengine.Deps) (any, error) {
				resumeOnWake, err := chooseResumeOnWake(cmd.Flags().Changed(resumeOnWakeFlag), resume, fabricengine.ConfigDirs(location))
				if err != nil {
					return nil, err
				}
				return hibernateengine.Submit(deps, hibernateengine.SubmitRequest{After: after, AfterAll: afterAll, ResumeOnWake: resumeOnWake})
			})
		},
	}
	cmd.Flags().StringVar(&after, "after", "", "hibernate once the batten run of this slug has finished its Land row")
	cmd.Flags().BoolVar(&afterAll, "after-all", false, "hibernate once no batten run is in flight")
	cmd.Flags().BoolVar(&resume, resumeOnWakeFlag, false, "lift the hub pause on the wake, so paused runs go on by themselves; overrides "+resumeOnWakeName+" for this request")
	return cmd
}

// chooseResumeOnWake reports whether a request's wake lifts the hub pause.
// It returns the flag's value when the flag was given, else hibernate.resume_on_wake read from dirs.
func chooseResumeOnWake(flagGiven, flag bool, dirs configengine.Dirs) (bool, error) {
	if flagGiven {
		return flag, nil
	}
	cfg, err := hibernateconfig.LoadConfig(dirs)
	if err != nil {
		return false, err
	}
	return cfg.ResumeOnWake, nil
}

// cancelCmd returns the `hibernate cancel` verb.
func cancelCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "cancel",
		Short:       "withdraw the pending hibernate request and lift its pause",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to keep the machine awake after all, once a hibernate has been asked for.

Ends the pending request and lifts its pause; the prime's dobby drops
it at its next step. With no request, or an ended one, it succeeds with nothing
cancelled, still lifting a pause an ended one left or kept. A pause someone has
since asked for stays. Once the machine is going into hibernation it is refused
until the wake. Only the orch or an external caller may cancel.

Example:
  lym hibernate cancel`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runVerb(cmd, "cancel", func(_ *lymcwd.Location, deps hibernateengine.Deps) (any, error) {
				return hibernateengine.Cancel(deps)
			})
		},
	}
}

// statusCmd returns the `hibernate status` verb, which any caller may run since it writes nothing.
func statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "status",
		Short:       "print the hibernate request and whether the dobby that carries it runs",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to see why the machine has not slept.

Prints the request, its phase and last reason, and
whether the prime's dobby runs. Writes nothing; any caller may run it.

Example:
  lym hibernate status`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runVerb(cmd, "status", func(_ *lymcwd.Location, deps hibernateengine.Deps) (any, error) {
				return hibernateengine.Status(deps)
			})
		},
	}
}
