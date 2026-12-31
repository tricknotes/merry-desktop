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
	"github.com/tricknotes/merry-desktop/internal/inventory"
)

const envUsage = `使い方: merry env [-f ファイル] <操作>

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
`

const upUsage = `使い方: merry up [-f ファイル] [docker compose up のオプションとサービス]

足りない環境変数を確かめ、値を取り出して docker compose up -d に渡します。
値の取り出し方が決まっていない変数は、ターミナルで聞きます(次からは聞きません)。
`

// exitCode is how a command that merry ran for the user ended.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("終了コード %d", int(e)) }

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
				return nil, nil, errors.New("-f にファイルを指定してください")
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
	cmd := p.place.Compose(append([]string{"up", "-d"}, rest...)...)
	err = attached(envs.Script(p.place, p.config, p.view, skip, true, cmd...))
	if err != nil {
		a.explainUp(ctx, p)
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
	fmt.Fprintf(a.out, "値のない環境変数が %d 個あります: %s\n", len(p.view.Missing()), strings.Join(p.view.Missing(), ", "))
	fmt.Fprintln(a.out, "取り出し方を一度決めると、次からは聞きません。値は保存しません。")
	for _, with := range p.view.WithSuggestions {
		answer, err := prompt(a.out, in, fmt.Sprintf("\n%s でまとめて渡しますか? [y/N]: ", with))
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
		fmt.Fprintf(a.out, "\n%s(使うサービス: %s)\n", v.Name, strings.Join(v.Services, ", "))
		for i, s := range v.Suggestions {
			fmt.Fprintf(a.out, "  %d) %s\n", i+1, s)
		}
		for {
			question := "値を出すコマンド"
			if len(v.Suggestions) > 0 {
				question = "番号か、値を出すコマンド"
			}
			if !v.Required {
				question += "(- なくてもよい、Enter 今回は空のまま)"
			}
			answer, err := prompt(a.out, in, question+": ")
			if err != nil {
				return nil, missingError(p.view)
			}
			if n, err := strconv.Atoi(answer); err == nil && n >= 1 && n <= len(v.Suggestions) {
				answer = v.Suggestions[n-1]
			}
			if v.Required && (answer == "" || answer == "-") {
				fmt.Fprintln(a.out, "この変数がないと、docker compose は起動しません。")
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
	fmt.Fprintf(&b, "値のない環境変数があります: %s\n次のように、値を出すコマンドを決めてください(値は保存しません)。\n", strings.Join(v.Missing(), ", "))
	for _, with := range v.WithSuggestions {
		fmt.Fprintf(&b, "  merry env with %s\n", shellWord(with))
	}
	for _, x := range v.Variables {
		if x.State != envs.Missing {
			continue
		}
		command := "'コマンド'"
		if len(x.Suggestions) > 0 {
			command = shellWord(x.Suggestions[0])
		}
		fmt.Fprintf(&b, "  merry env set %s %s\n", x.Name, command)
	}
	b.WriteString("なくてもよいものは merry env skip 名前 で除きます。")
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
		return fmt.Errorf("merry env %s の指定が違います(コマンドは引用符で囲みます)\n\n%s", op, envUsage)
	}
	if (op == "set" || op == "skip" || op == "unset") && !envs.ValidName(args[0]) {
		return fmt.Errorf("環境変数の名前ではありません: %s", args[0])
	}
	switch op {
	case "", "set", "with", "skip", "unset", "check", "run":
	default:
		return fmt.Errorf("%q という操作はありません\n\n%s", op, envUsage)
	}
	p, err := a.here(ctx, files)
	if err != nil {
		return err
	}
	switch op {
	case "":
		fset := flag.NewFlagSet("env", flag.ContinueOnError)
		asJSON := fset.Bool("json", false, "JSON で出力する")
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
			return fmt.Errorf("Compose ファイルは %s を使っていません", args[0])
		}
		ok, err := a.setCommand(ctx, p, args[0], args[1])
		if err == nil && !ok {
			err = errors.New("保存しませんでした")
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
			return errors.New("実行するコマンドを指定してください")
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
			fmt.Fprintf(a.out, "%s: 値がありません。\n", v.Name)
		}
	}
	if p.config.With != "" {
		if err := attached(envs.Script(p.place, p.config, p.view, nil, true, "true")); err != nil {
			return err
		}
		fmt.Fprintf(a.out, "%s: 必要な変数がそろいました。\n", p.config.With)
	}
	if failed > 0 {
		return fmt.Errorf("値を用意できない環境変数が %d 個あります", failed)
	}
	return nil
}

var envStates = map[envs.State]string{
	envs.Set: "✓ 環境変数か .env にある", envs.Default: "✓ Compose ファイルの既定値", envs.Command: "✓ コマンド",
	envs.With: "… まとめて渡すコマンドから(起動のときに確かめる)", envs.Optional: "- なくてもよい", envs.Missing: "✗ 値がない",
}

func printEnv(out io.Writer, v envs.View) {
	if v.With != "" {
		fmt.Fprintf(out, "まとめて渡すコマンド: %s\n", v.With)
	}
	if len(v.Variables) == 0 {
		fmt.Fprintln(out, "Compose ファイルは環境変数を使っていません。")
	}
	for _, x := range v.Variables {
		fmt.Fprintf(out, "%s: %s", x.Name, envStates[x.State])
		if x.Command != "" {
			fmt.Fprintf(out, " %s", x.Command)
		}
		if len(x.Services) > 0 {
			fmt.Fprintf(out, "(%s)", strings.Join(x.Services, ", "))
		}
		fmt.Fprintln(out)
		if x.State == envs.Missing {
			for _, s := range x.Suggestions {
				fmt.Fprintf(out, "    候補: merry env set %s %s\n", x.Name, shellWord(s))
			}
		}
	}
	if len(v.Missing()) > 0 && v.With == "" {
		for _, w := range v.WithSuggestions {
			fmt.Fprintf(out, "まとめて渡す候補: merry env with %s\n", shellWord(w))
		}
	}
}

// explainUp says, after docker compose failed, who has the ports and names it
// needs. The error itself went to the terminal.
func (a *app) explainUp(ctx context.Context, p project) {
	words := p.place.Compose("config", "--no-interpolate", "--format", "json")
	for i, w := range words {
		words[i] = shellWord(w)
	}
	out, err := p.place.Shell(ctx, "cd "+shellWord(p.place.Dir)+" && exec "+strings.Join(words, " ")+" </dev/null")
	if err != nil {
		return
	}
	name, declared, err := inventory.ParseProject([]byte(out))
	if err != nil {
		return
	}
	snap, err := a.board.Load(ctx)
	if err != nil {
		return
	}
	var said []string
	say := func(c inventory.Conflict) {
		if r := c.Reason(); !slices.Contains(said, r) {
			said = append(said, r)
			fmt.Fprintln(os.Stderr, "merry:", r)
		}
	}
	for _, c := range inventory.NameConflicts(snap, name, declared) {
		say(c)
	}
	for _, q := range snap.Projects {
		if q.Name == name {
			for _, c := range q.Conflicts() {
				say(c)
			}
		}
	}
}
