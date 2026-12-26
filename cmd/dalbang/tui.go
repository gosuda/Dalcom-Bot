package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"gosuda.org/dalbang/internal/in/tui"
)

type tuiFlags struct {
	server  string
	email   string
	theme   string
	calm    bool
	noColor bool
}

func tuiCommand(args []string) error {
	flags := flag.NewFlagSet("tui", flag.ContinueOnError)
	var tf tuiFlags
	flags.StringVar(&tf.server, "server", os.Getenv("DALBANG_SERVER"), "dalbang server `url` (default http://127.0.0.1:8080)")
	flags.StringVar(&tf.email, "email", os.Getenv("DALBANG_EMAIL"), "account `email` to sign in as")
	flags.StringVar(&tf.theme, "theme", "night", "calm color `palette`: night, soft-night, day, soft-day, high-contrast")
	flags.BoolVar(&tf.calm, "calm", false, "start in quiet focus mode with side rail collapsed")
	flags.BoolVar(&tf.noColor, "no-color", false, "disable ANSI colors (also enabled by NO_COLOR)")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}

		return err
	}

	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q; %s", flags.Arg(0), usage)
	}

	client, appOpts, err := buildTUISession(tf)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := authenticateTUI(ctx, client, strings.TrimSpace(tf.email)); err != nil {
		return err
	}

	return tui.NewApp(appOpts).Run(ctx)
}

func buildTUISession(tf tuiFlags) (*tui.Client, tui.Options, error) {
	addr := strings.TrimSpace(tf.server)
	if addr == "" {
		addr = "http://127.0.0.1:8080"
	}

	theme, ok := tui.ParseTheme(tf.theme)
	if !ok {
		return nil, tui.Options{}, fmt.Errorf("unknown -theme %q; choose night, soft-night, day, soft-day or high-contrast", tf.theme)
	}

	_, envNoColor := os.LookupEnv("NO_COLOR")
	plain := tf.noColor || envNoColor || os.Getenv("TERM") == "dumb"

	client, err := tui.NewClient(addr, nil)
	if err != nil {
		return nil, tui.Options{}, err
	}

	return client, tui.Options{
		Client:  client,
		Theme:   theme,
		NoColor: plain,
		Calm:    tf.calm,
		In:      os.Stdin,
		Out:     os.Stdout,
		InFD:    int(os.Stdin.Fd()),
		OutFD:   int(os.Stdout.Fd()),
	}, nil
}

func authenticateTUI(ctx context.Context, client *tui.Client, initialEmail string) error {
	if tok := strings.TrimSpace(os.Getenv("DALBANG_TOKEN")); tok != "" {
		client.SetAccessToken(tok)

		return nil
	}

	return promptSignIn(ctx, client, initialEmail)
}

func promptSignIn(ctx context.Context, client *tui.Client, initialEmail string) error {
	reader := bufio.NewReader(os.Stdin)
	email := initialEmail

	if email == "" {
		fmt.Fprint(os.Stderr, "Email: ")
		line, err := reader.ReadString('\n')
		if err != nil {
			return fmt.Errorf("read email: %w", err)
		}

		email = strings.TrimSpace(line)
	}

	password := os.Getenv("DALBANG_PASSWORD")
	if password == "" {
		fmt.Fprint(os.Stderr, "Password: ")
		pw, err := tui.ReadPassword(int(os.Stdin.Fd()), reader)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return fmt.Errorf("read password: %w", err)
		}

		password = pw
	}

	return client.SignIn(ctx, email, password)
}
