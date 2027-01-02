package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"lykeion/server/internal/apikeys"
)

// daemonKeyCmd manages the API keys colleagues' runs use on this machine. It
// works before sign-in: the keys belong to the machine, not to a workspace.
func daemonKeyCmd(e *env, goos string, check func(ctx context.Context, vendor, key string) error) *cobra.Command {
	key := &cobra.Command{
		Use: "key", Short: "Manage the API keys your colleagues' runs use on this machine",
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
	}
	add := &cobra.Command{
		Use: "add anthropic|openai|openrouter|deepseek", Short: "Save an API key; it stays on this machine and pays for colleagues' runs",
		Args: cobra.ExactArgs(1), ValidArgs: apikeys.Vendors,
		RunE: func(cmd *cobra.Command, args []string) error {
			if goos != "linux" {
				return errors.New("Colleagues' studies run only on shared Linux machines.")
			}
			vendor := args[0]
			if err := apikeys.Known(vendor); err != nil {
				return err
			}
			value, err := readSecret(cmd.Context(), e.in, e.out, apikeys.Name(vendor)+" API key: ")
			if err != nil {
				return err
			}
			if err := apikeys.Shape(vendor, value); err != nil {
				return err
			}
			if err := check(cmd.Context(), vendor, value); err != nil {
				return err
			}
			if err := apikeys.Set(vendor, value); err != nil {
				return err
			}
			clis, them := whoUses(vendor)
			_, err = fmt.Fprintf(e.out, "Saved. On this machine, colleagues can now use %s, when you share %s. Your key pays for their runs, so set a spending limit with %s.\n", clis, them, apikeys.Name(vendor))
			return err
		},
	}
	list := &cobra.Command{
		Use: "list", Short: "List the saved keys by their last four characters", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			keys, err := apikeys.Load()
			if err != nil {
				return err
			}
			none := true
			for _, vendor := range apikeys.Vendors {
				if k := keys[vendor]; k != "" {
					none = false
					fmt.Fprintf(e.out, "%-10s  …%s\n", apikeys.Name(vendor), k[max(0, len(k)-4):])
				}
			}
			if none {
				fmt.Fprintln(e.out, "No API keys saved.")
			}
			return nil
		},
	}
	remove := &cobra.Command{
		Use: "remove anthropic|openai|openrouter|deepseek", Short: "Delete a saved key", Args: cobra.ExactArgs(1), ValidArgs: apikeys.Vendors,
		RunE: func(_ *cobra.Command, args []string) error {
			if err := apikeys.Known(args[0]); err != nil {
				return err
			}
			if err := apikeys.Remove(args[0]); err != nil {
				return err
			}
			_, err := fmt.Fprintln(e.out, "Removed. Colleagues' open runs can no longer use it.")
			return err
		},
	}
	key.AddCommand(add, list, remove)
	return key
}

// whoUses names the CLIs colleagues can use with vendor's key, and how to say
// "share".
func whoUses(vendor string) (string, string) {
	hermes := "Hermes Agent if its profile uses " + apikeys.Name(vendor)
	switch vendor {
	case "anthropic":
		return "Claude Code, and " + hermes, "them"
	case "openai":
		return "Codex, and " + hermes, "them"
	}
	return hermes, "it"
}

// readSecret reads one line. At a terminal the line isn't shown, and the
// terminal shows typing again afterwards, also on Ctrl-C.
func readSecret(ctx context.Context, in io.Reader, out io.Writer, prompt string) (string, error) {
	if f, ok := in.(*os.File); ok {
		if fi, err := f.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
			stty := func(arg string) error {
				c := exec.Command("stty", arg)
				c.Stdin = f
				return c.Run()
			}
			var stop context.CancelFunc
			ctx, stop = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
			defer stop()
			if err := stty("-echo"); err != nil {
				return "", errors.New("can't hide what you type here; pipe the key in instead")
			}
			defer func() { _ = stty("echo"); fmt.Fprintln(out) }()
			fmt.Fprint(out, prompt)
		}
	}
	type read struct {
		line string
		err  error
	}
	got := make(chan read, 1)
	go func() {
		line, err := bufio.NewReader(in).ReadString('\n')
		got <- read{strings.TrimSpace(line), err}
	}()
	select {
	case <-ctx.Done():
		return "", errors.New("no key was saved")
	case r := <-got:
		if r.err != nil && !errors.Is(r.err, io.EOF) {
			return "", r.err
		}
		return r.line, nil
	}
}
