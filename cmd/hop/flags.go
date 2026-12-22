package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// envName is the variable that sets a flag: --data-dir is HOP_DATA_DIR.
func envName(flagName string) string {
	return "HOP_" + strings.ToUpper(strings.ReplaceAll(flagName, "-", "_"))
}

// parseFlags sets the flags from their HOP_* variables and then from args, so
// the command line wins. An empty variable counts as not set. Flags may come
// before, between and after the positional arguments, of which there must be
// exactly as many as names in positional. For -h it prints the help, starting
// with about, and returns flag.ErrHelp.
//
// fs.Name() is what follows "hop" on the command line.
func parseFlags(fs *flag.FlagSet, args []string, out io.Writer, about string, positional ...string) ([]string, error) {
	fs.SetOutput(io.Discard)
	envErr := setFromEnvironment(fs)
	values, err := parseInterleaved(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		_, _ = io.WriteString(out, helpText(fs, about, positional))
		return nil, err
	}
	if err == nil {
		err = envErr
	}
	switch {
	case err != nil:
	case len(values) < len(positional):
		err = fmt.Errorf("缺少参数：%s", strings.Join(positional[len(values):], " "))
	case len(values) > len(positional):
		err = fmt.Errorf("多余的参数：%s", strings.Join(values[len(positional):], " "))
	}
	if err != nil {
		return nil, usageError{fmt.Sprintf("%v\n执行 hop %s -h 查看用法。", err, fs.Name())}
	}
	return values, nil
}

func setFromEnvironment(fs *flag.FlagSet) error {
	var failed error
	fs.VisitAll(func(f *flag.Flag) {
		name := envName(f.Name)
		value := os.Getenv(name)
		if value == "" || failed != nil {
			return
		}
		if err := fs.Set(f.Name, value); err != nil {
			failed = fmt.Errorf("环境变量 %s 的值 %q 无效：%w", name, value, err)
		}
	})
	return failed
}

// parseInterleaved goes on after each positional argument, where flag.Parse stops.
func parseInterleaved(fs *flag.FlagSet, args []string) (positional []string, err error) {
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if parsed := len(args) - len(rest); parsed > 0 && args[parsed-1] == "--" {
			return append(positional, rest...), nil
		}
		if len(rest) == 0 {
			return positional, nil
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}

func helpText(fs *flag.FlagSet, about string, positional []string) string {
	var b strings.Builder
	b.WriteString("用法：hop " + strings.Join(append([]string{fs.Name()}, positional...), " "))
	var flags strings.Builder
	fs.VisitAll(func(f *flag.Flag) {
		kind, usage := flag.UnquoteUsage(f)
		fmt.Fprintf(&flags, "  --%s %s\n      %s", f.Name, kind, usage)
		if f.DefValue != "" {
			fmt.Fprintf(&flags, "，默认 %s", f.DefValue)
		}
		fmt.Fprintf(&flags, "。环境变量 %s\n", envName(f.Name))
	})
	if flags.Len() > 0 {
		b.WriteString(" [选项]")
	}
	b.WriteString("\n\n" + about + "\n")
	if flags.Len() > 0 {
		b.WriteString("\n选项（命令行优先于环境变量）：\n" + flags.String())
	}
	return b.String()
}
