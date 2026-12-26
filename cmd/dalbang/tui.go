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

func tuiCommand(args []string) error {
	flags := flag.NewFlagSet("tui", flag.ContinueOnError)
	serverURL := flags.String("server", os.Getenv("DALBANG_SERVER"), "dalbang server `url` (default http://127.0.0.1:8080)")
	email := flags.String("email", os.Getenv("DALBANG_EMAIL"), "account `email` to sign in as")
	token := flags.String("token", os.Getenv("DALBANG_TOKEN"), "bearer access `token` (or DALBANG_TOKEN)")
	themeRaw := flags.String("theme", "night", "calm color `palette`: night, soft-night, day, soft-day, high-contrast")
	calm := flags.Bool("calm", false, "start in quiet focus mode with side rail collapsed")
	noColor := flags.Bool("no-color", false, "disable ANSI colors (also enabled by NO_COLOR)")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}

		return err
	}

	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q; %s", flags.Arg(0), usage)
	}

	addr := strings.TrimSpace(*serverURL)
	if addr == "" {
		addr = "http://127.0.0.1:8080"
	}

	theme, ok := tui.ParseTheme(*themeRaw)
	if !ok {
		return fmt.Errorf("unknown -theme %q; choose night, soft-night, day, soft-day or high-contrast", *themeRaw)
	}

	_, envNoColor := os.LookupEnv("NO_COLOR")
	plain := *noColor || envNoColor || os.Getenv("TERM") == "dumb"

	client, err := tui.NewClient(addr, nil)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if strings.TrimSpace(*token) != "" {
		client.SetAccessToken(*token)
	} else {
		if err := promptSignIn(ctx, client, strings.TrimSpace(*email)); err != nil {
			return err
		}
	}

	app := tui.NewApp(tui.Options{
		Client:  client,
		Theme:   theme,
		NoColor: plain,
		Calm:    *calm,
		In:      os.Stdin,
		Out:     os.Stdout,
		InFD:    int(os.Stdin.Fd()),
		OutFD:   int(os.Stdout.Fd()),
	})

	return app.Run(ctx)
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
		line, err := reader.ReadString('\n')
		if err != nil {
			return fmt.Errorf("read password: %w", err)
		}

		password = strings.TrimRight(line, "\r\n")
	}

	return client.SignIn(ctx, email, password)
}
