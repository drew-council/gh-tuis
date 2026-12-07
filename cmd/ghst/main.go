package main

import (
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"github.com/drew-council/gh-tuis/internal/cache"
	"github.com/drew-council/gh-tuis/internal/config"
	"github.com/drew-council/gh-tuis/internal/demo/stackdemo"
	"github.com/drew-council/gh-tuis/internal/desktop"
	"github.com/drew-council/gh-tuis/internal/ghst"
	"github.com/drew-council/gh-tuis/internal/git"
	"github.com/drew-council/gh-tuis/internal/stack"
)

func main() {
	if err := rootCmd().Execute(); err != nil {
		os.Exit(1)
	}
}

func rootCmd() *cobra.Command {
	var opts ghst.Options
	var dir, reviewIn string
	cmd := &cobra.Command{
		Use:          "ghst",
		Short:        "A terminal UI for gh-stack stacks",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if config.ForCompletion(cmd) {
				return nil
			}
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			if err := cfg.ApplyGhst(cmd.Flags()); err != nil {
				return err
			}
			opts.Theme = cfg.Theme
			if opts.Reviews, err = desktop.NewReviews(reviewIn); err != nil {
				return err
			}
			opts.RemoteInterval = max(opts.RemoteInterval, 5*time.Second)
			opts.PollInterval = max(opts.PollInterval, 250*time.Millisecond)
			return nil
		},
		RunE: func(*cobra.Command, []string) error { return run(dir, opts) },
	}

	// Flags for every command that shows the TUI.
	f := cmd.PersistentFlags()
	f.DurationVar(
		&opts.RemoteInterval,
		"interval",
		30*time.Second,
		"how often to refresh PR and CI state from GitHub",
	)
	f.DurationVar(
		&opts.PollInterval,
		"poll",
		2*time.Second,
		"how often to check local branches for changes",
	)
	f.StringVar(
		&opts.ReviewCmd,
		"review-cmd",
		"tuicr -r {range}",
		"review command; {range} becomes base..head",
	)
	f.StringVar(
		&opts.ReviewPRCmd,
		"review-pr-cmd",
		"tuicr pr {pr}",
		"review command for a single branch with an open PR; {pr} becomes its number (empty: always review the range)",
	)
	f.StringVar(
		&reviewIn,
		"review-in",
		"auto",
		"where reviews open: "+desktop.ReviewPlaces+"; reviews open on GitHub when the review command is not installed",
	)

	cmd.Flags().StringVarP(&dir, "dir", "C", ".", "run as if started in `dir`")
	cmd.Flags().IntVar(
		&opts.StackNumber,
		"stack",
		0,
		"stack `number` to show at startup (default: the checked out stack)",
	)

	cmd.AddCommand(demoCmd(&opts))
	return cmd
}

func demoCmd(opts *ghst.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "demo",
		Short: "Show made-up stacks to try the UI",
		Long: "Show made-up stacks and pull requests instead of a repository's.\n" +
			"Commands still run, in an empty temporary directory, so they fail without touching anything.",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error { return runDemo(*opts) },
	}
}

func run(dir string, opts ghst.Options) error {
	repo, err := git.Open(dir)
	if err != nil {
		return err
	}
	// gh, and go-gh's repository detection, work in the current directory.
	if err := os.Chdir(repo.Root); err != nil {
		return err
	}
	// Without a cache the TUI still works, only slower to show PRs.
	cacheDir, err := cache.Dir()
	if err == nil {
		opts.Cache, err = cache.Open(cacheDir)
	}
	opts.CacheErr = err
	_, err = tea.NewProgram(ghst.New(stack.NewSource(repo), opts)).Run()
	opts.Cache.Close()
	return err
}

// runDemo shows the demo stacks. Commands run in an empty directory, so they
// fail without touching any repository.
func runDemo(opts ghst.Options) error {
	dir, err := os.MkdirTemp("", "ghst-demo-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.Chdir(dir); err != nil {
		return err
	}
	remote := &stackdemo.Remote{Delay: 600 * time.Millisecond}
	// Reviews run, and fail, like other commands, rather than opening the
	// made-up PRs on GitHub.
	opts.Reviews.Browser = false
	opts.Reviews.Installed = func(string) bool { return true }
	opts.Connect = func(string) (ghst.Remote, error) { return remote, nil }
	_, err = tea.NewProgram(ghst.New(stackdemo.NewSource(time.Now, dir), opts)).Run()
	return err
}
