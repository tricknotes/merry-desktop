package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/tricknotes/merry-desktop/internal/envs"
	"github.com/tricknotes/merry-desktop/internal/host"
	"github.com/tricknotes/merry-desktop/internal/i18n"
)

var envUsage = i18n.Lazy(`使い方: merry env [-f ファイル] <操作>

  (なし)               環境変数の一覧を表示する(値は表示しない。-json で JSON)
  set 名前 'コマンド'   値を出すコマンドを決める(例: 'pass show shop/db'、'op read op://dev/shop/db')
  with 'コマンド'       変数をまとめて渡すコマンドを決める。うしろに docker compose が付く
                       (例: 'op run --env-file=.env.tpl --'、'direnv exec .')
  skip 名前            なくてもよい変数にする
  unset 名前 | with    決めたことを取り消す
  check                決めたコマンドで値を取り出せるか確かめる(値は表示しない)
  run -- コマンド       変数を渡してコマンドを実行する
                       (例: merry env run -- docker compose run --rm app bash)

設定は、同じリポジトリの worktree で共通です。保存するのはコマンドだけで、値は保存しません。
`, `usage: merry env [-f FILE] <operation>

  (none)                list the environment variables (without their values; -json prints JSON)
  set NAME 'COMMAND'    choose the command that prints the value (such as 'pass show shop/db', 'op read op://dev/shop/db')
  with 'COMMAND'        choose a command that passes all variables; docker compose goes after it
                        (such as 'op run --env-file=.env.tpl --', 'direnv exec .')
  skip NAME             make a variable optional
  unset NAME | with     undo a choice
  check                 check that the commands give a value (without showing it)
  run -- COMMAND        run a command with the variables
                        (such as merry env run -- docker compose run --rm app bash)

Worktrees of a repository share these settings. Only the commands are stored, not the values.
`)

var upUsage = i18n.Lazy(`使い方: merry up [-f ファイル] [docker compose up のオプションとサービス]

足りない環境変数を確かめ、値を取り出して docker compose up -d に渡します。
値の取り出し方が決まっていない変数は、ターミナルで聞きます(次からは聞きません)。
merry link でつないだプロジェクトは、先に起動します。
`, `usage: merry up [-f FILE] [options and services of docker compose up]

Checks for missing environment variables, gets the values and passes them to docker compose up -d.
Asks in the terminal where a value comes from if that is not known yet (only once).
Projects linked with merry link start first.
`)

// exitCode is how a command that merry ran for the user ended.
type exitCode int

func (e exitCode) Error() string {
	return fmt.Sprintf(i18n.T("終了コード %d", "exit code %d"), int(e))
}

// takeFiles reads the leading -f options. The rest is not for merry.
func takeFiles(args []string) (files, rest []string, err error) {
	for len(args) > 0 {
		name, value, inline := strings.Cut(args[0], "=")
		if name != "-f" && name != "--file" {
			break
		}
		args = args[1:]
		if !inline {
			if len(args) == 0 {
				return nil, nil, errors.New(i18n.T("-f にファイルを指定してください", "Give a file after -f"))
			}
			value, args = args[0], args[1:]
		}
		files = append(files, value)
	}
	return files, args, nil
}

func isHelp(args []string) bool {
	return len(args) > 0 && (args[0] == "-h" || args[0] == "-help" || args[0] == "--help")
}

// project is the Compose project of the current folder.
type project struct {
	place  envs.Place
	config envs.Config
	view   envs.View
}

func (a *app) here(ctx context.Context, files []string) (project, error) {
	var p project
	dir, err := os.Getwd()
	if err != nil {
		return p, err
	}
	if p.place, err = a.envs.Dir(dir, files); err != nil {
		return p, err
	}
	return p, a.read(ctx, &p)
}

func (a *app) read(ctx context.Context, p *project) (err error) {
	if p.config, err = a.envs.Store.Get(p.place.Key); err != nil {
		return err
	}
	p.view, err = envs.Read(ctx, p.place, p.config)
	return err
}

func (a *app) up(ctx context.Context, args []string) error {
	if isHelp(args) {
		fmt.Fprint(a.out, upUsage)
		return nil
	}
	files, rest, err := takeFiles(args)
	if err != nil {
		return err
	}
	p, err := a.here(ctx, files)
	if err != nil {
		return err
	}
	var skip []string
	if len(p.view.Missing()) > 0 {
		if skip, err = a.ask(ctx, &p, os.Stdin); err != nil {
			return err
		}
	}
	if err := a.startNeeds(ctx, p.place); err != nil {
		return err
	}
	cmd := p.place.Compose(append([]string{"up", "-d"}, rest...)...)
	err = attached(envs.Script(p.place, p.config, p.view, skip, true, cmd...))
	if err != nil {
		a.explainUp(ctx, p.place)
	}
	return err
}

// attached runs a script in the terminal of the user.
func attached(script string) error {
	// Not bound to the context: Ctrl+C reaches docker compose, which ends by itself.
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = host.ShellEnv()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exitCode(max(exit.ExitCode(), 1))
	}
	return err
}

// ask lets the user choose, once, where missing values come from. It returns
// the variables to leave empty this time.
func (a *app) ask(ctx context.Context, p *project, stdin *os.File) ([]string, error) {
	in := bufio.NewReader(stdin)
	st, err := stdin.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return nil, missingError(p.view)
	}
	fmt.Fprintf(a.out, i18n.T("値のない環境変数が %d 個あります: %s\n", "Environment variables without a value (%d): %s\n"), len(p.view.Missing()), strings.Join(p.view.Missing(), ", "))
	fmt.Fprintln(a.out, i18n.T("取り出し方を一度決めると、次からは聞きません。値は保存しません。", "Say once where the values come from, and you are not asked again. The values are not stored."))
	for _, with := range p.view.WithSuggestions {
		answer, err := prompt(a.out, in, fmt.Sprintf(i18n.T("\n%s でまとめて渡しますか? [y/N]: ", "\nPass them all with %s? [y/N]: "), with))
		if err != nil {
			return nil, missingError(p.view)
		}
		if strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes") {
			if err := a.envs.Store.Update(p.place.Key, func(c *envs.Config) { c.With = with }); err != nil {
				return nil, err
			}
			return nil, a.read(ctx, p) // what is still missing shows at the start
		}
	}
	var skip []string
	for _, v := range p.view.Variables {
		if v.State != envs.Missing {
			continue
		}
		fmt.Fprintf(a.out, i18n.T("\n%s(使うサービス: %s)\n", "\n%s (used by: %s)\n"), v.Name, strings.Join(v.Services, ", "))
		for i, s := range v.Suggestions {
			fmt.Fprintf(a.out, "  %d) %s\n", i+1, s)
		}
		for {
			question := i18n.T("値を出すコマンド", "Command that prints the value")
			if len(v.Suggestions) > 0 {
				question = i18n.T("番号か、値を出すコマンド", "Number, or a command that prints the value")
			}
			if !v.Required {
				question += i18n.T("(- なくてもよい、Enter 今回は空のまま)", " (- if it is optional, Enter to leave it empty this time)")
			}
			answer, err := prompt(a.out, in, question+": ")
			if err != nil {
				return nil, missingError(p.view)
			}
			if n, err := strconv.Atoi(answer); err == nil && n >= 1 && n <= len(v.Suggestions) {
				answer = v.Suggestions[n-1]
			}
			if v.Required && (answer == "" || answer == "-") {
				fmt.Fprintln(a.out, i18n.T("この変数がないと、docker compose は起動しません。", "docker compose does not start without this variable."))
				continue
			}
			if answer == "" {
				skip = append(skip, v.Name)
				break
			}
			if answer == "-" {
				if err := a.setSource(*p, v.Name, envs.Source{Optional: true}); err != nil {
					return nil, err
				}
				break
			}
			ok, err := a.setCommand(ctx, *p, v.Name, answer)
			if err != nil {
				return nil, err
			}
			if ok {
				break
			}
		}
	}
	return skip, a.read(ctx, p)
}

func prompt(out io.Writer, in *bufio.Reader, question string) (string, error) {
	fmt.Fprint(out, question)
	line, err := in.ReadString('\n')
	if err != nil {
		fmt.Fprintln(out)
	}
	return strings.TrimSpace(line), err
}

func missingError(v envs.View) error {
	var b strings.Builder
	fmt.Fprintf(&b, i18n.T("値のない環境変数があります: %s\n次のように、値を出すコマンドを決めてください(値は保存しません)。\n", "Environment variables without a value: %s\nChoose a command that prints each value, as follows (the values are not stored).\n"), strings.Join(v.Missing(), ", "))
	for _, with := range v.WithSuggestions {
		fmt.Fprintf(&b, "  merry env with %s\n", shellWord(with))
	}
	for _, x := range v.Variables {
		if x.State != envs.Missing {
			continue
		}
		command := i18n.T("'コマンド'", "'command'")
		if len(x.Suggestions) > 0 {
			command = shellWord(x.Suggestions[0])
		}
		fmt.Fprintf(&b, "  merry env set %s %s\n", x.Name, command)
	}
	b.WriteString(i18n.T("なくてもよいものは merry env skip 名前 で除きます。", "For the ones that are optional, use merry env skip NAME."))
	return errors.New(b.String())
}

func shellWord(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (a *app) setSource(p project, name string, s envs.Source) error {
	return a.envs.Store.Update(p.place.Key, func(c *envs.Config) { c.Vars[name] = s })
}

// setCommand tries a command and keeps it, unless it cannot be run at all.
func (a *app) setCommand(ctx context.Context, p project, name, command string) (bool, error) {
	try, err := envs.TryCommand(ctx, p.place, command)
	if err != nil {
		return false, err
	}
	fmt.Fprintf(a.out, "%s: %s\n", name, try.Message)
	if try.Unknown {
		return false, nil
	}
	return true, a.setSource(p, name, envs.Source{Command: command})
}

func (a *app) env(ctx context.Context, args []string) error {
	if isHelp(args) {
		fmt.Fprint(a.out, envUsage)
		return nil
	}
	files, args, err := takeFiles(args)
	if err != nil {
		return err
	}
	op := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		op, args = args[0], args[1:]
	}
	wants := map[string]int{"set": 2, "with": 1, "skip": 1, "unset": 1, "check": 0}
	if n, ok := wants[op]; ok && len(args) != n {
		return fmt.Errorf(i18n.T("merry env %s の指定が違います(コマンドは引用符で囲みます)\n\n%s", "Wrong arguments for merry env %s (put the command in quotes)\n\n%s"), op, envUsage)
	}
	if (op == "set" || op == "skip" || op == "unset") && !envs.ValidName(args[0]) {
		return fmt.Errorf(i18n.T("環境変数の名前ではありません: %s", "Not the name of an environment variable: %s"), args[0])
	}
	switch op {
	case "", "set", "with", "skip", "unset", "check", "run":
	default:
		return fmt.Errorf(i18n.T("%q という操作はありません\n\n%s", "There is no operation %q\n\n%s"), op, envUsage)
	}
	p, err := a.here(ctx, files)
	if err != nil {
		return err
	}
	switch op {
	case "":
		fset := flag.NewFlagSet("env", flag.ContinueOnError)
		asJSON := fset.Bool("json", false, i18n.T("JSON で出力する", "print JSON"))
		if err := fset.Parse(args); err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(a.out, p.view)
		}
		printEnv(a.out, p.view)
	case "set":
		known := slices.ContainsFunc(p.view.Variables, func(v envs.Variable) bool { return v.Name == args[0] })
		if !known {
			return fmt.Errorf(i18n.T("Compose ファイルは %s を使っていません", "The Compose files do not use %s"), args[0])
		}
		ok, err := a.setCommand(ctx, p, args[0], args[1])
		if err == nil && !ok {
			err = errors.New(i18n.T("保存しませんでした", "It was not saved"))
		}
		return err
	case "with":
		return a.envs.Store.Update(p.place.Key, func(c *envs.Config) { c.With = strings.TrimSpace(args[0]) })
	case "skip":
		return a.setSource(p, args[0], envs.Source{Optional: true})
	case "unset":
		return a.envs.Store.Update(p.place.Key, func(c *envs.Config) {
			if args[0] == "with" {
				c.With = ""
			} else {
				delete(c.Vars, args[0])
			}
		})
	case "check":
		return a.checkEnv(ctx, p)
	case "run":
		if len(args) > 0 && args[0] == "--" {
			args = args[1:]
		}
		if len(args) == 0 {
			return errors.New(i18n.T("実行するコマンドを指定してください", "Give a command to run"))
		}
		// Run it where the user is, not where the Compose file is.
		if dir, err := os.Getwd(); err == nil {
			args = append([]string{"sh", "-c", `cd "$1" && shift && exec "$@"`, "merry", dir}, args...)
		}
		return attached(envs.Script(p.place, p.config, p.view, nil, false, args...))
	}
	return nil
}

func (a *app) checkEnv(ctx context.Context, p project) error {
	failed := 0
	for _, v := range p.view.Variables {
		switch v.State {
		case envs.Command:
			try, err := envs.TryCommand(ctx, p.place, v.Command)
			if err != nil {
				return err
			}
			if !try.OK {
				failed++
			}
			fmt.Fprintf(a.out, "%s: %s\n", v.Name, try.Message)
		case envs.Missing:
			failed++
			fmt.Fprintf(a.out, i18n.T("%s: 値がありません。\n", "%s: no value.\n"), v.Name)
		}
	}
	if p.config.With != "" {
		if err := attached(envs.Script(p.place, p.config, p.view, nil, true, "true")); err != nil {
			return err
		}
		fmt.Fprintf(a.out, i18n.T("%s: 必要な変数がそろいました。\n", "%s: all required variables are set.\n"), p.config.With)
	}
	if failed > 0 {
		return fmt.Errorf(i18n.T("値を用意できない環境変数が %d 個あります", "Environment variables whose value is not available: %d"), failed)
	}
	return nil
}

var envStates = map[envs.State]i18n.Phrase{
	envs.Set: i18n.Lazy("✓ 環境変数か .env にある", "✓ set in the environment or .env"), envs.Default: i18n.Lazy("✓ Compose ファイルの既定値", "✓ default in the Compose file"), envs.Command: i18n.Lazy("✓ コマンド", "✓ command"),
	envs.With: i18n.Lazy("… まとめて渡すコマンドから(起動のときに確かめる)", "… from the command that passes them all (checked at the start)"), envs.Optional: i18n.Lazy("- なくてもよい", "- optional"), envs.Missing: i18n.Lazy("✗ 値がない", "✗ no value"),
	envs.Unused: i18n.Lazy("- 作っていないサービスだけが使う", "- only used by services that are not created"),
}

func printEnv(out io.Writer, v envs.View) {
	if v.With != "" {
		fmt.Fprintf(out, i18n.T("まとめて渡すコマンド: %s\n", "Command that passes them all: %s\n"), v.With)
	}
	if len(v.Variables) == 0 {
		fmt.Fprintln(out, i18n.T("Compose ファイルは環境変数を使っていません。", "The Compose files use no environment variables."))
	}
	for _, x := range v.Variables {
		fmt.Fprintf(out, "%s: %s", x.Name, envStates[x.State])
		if x.Command != "" {
			fmt.Fprintf(out, " %s", x.Command)
		}
		if len(x.Services) > 0 {
			fmt.Fprint(out, i18n.Paren(strings.Join(x.Services, ", ")))
		}
		fmt.Fprintln(out)
		if x.State == envs.Missing {
			for _, s := range x.Suggestions {
				fmt.Fprintf(out, i18n.T("    候補: merry env set %s %s\n", "    suggestion: merry env set %s %s\n"), x.Name, shellWord(s))
			}
		}
	}
	if len(v.Missing()) > 0 && v.With == "" {
		for _, w := range v.WithSuggestions {
			fmt.Fprintf(out, i18n.T("まとめて渡す候補: merry env with %s\n", "Suggestion to pass them all: merry env with %s\n"), shellWord(w))
		}
	}
}
