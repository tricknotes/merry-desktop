package envs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// The scripts run in the POSIX shell of the machine that has the project: this
// one, or a WSL distro. Values stay inside the shell: a script never prints one.

const mark = "@@merry "

// quote makes one shell word of s.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func quoteAll(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = quote(a)
	}
	return strings.Join(q, " ")
}

// sections splits the output of readScript at its marks.
func sections(out string) map[string]string {
	parts := map[string]string{}
	for _, s := range strings.Split("\n"+strings.ReplaceAll(out, "\r\n", "\n"), "\n"+mark)[1:] {
		name, body, _ := strings.Cut(s, "\n")
		parts[name] = body
	}
	return parts
}

func (p Place) enter() string {
	s := "cd " + quote(p.Dir) + " || exit 1\n"
	if p.Host != "" {
		s += "unset DOCKER_CONTEXT; export DOCKER_HOST=" + quote(p.Host) + "\n"
	}
	return s
}

func (p Place) docker() []string {
	if p.Context != "" {
		return []string{"docker", "--context", p.Context}
	}
	return []string{"docker"}
}

// Compose returns the docker compose command for the project.
func (p Place) Compose(args ...string) []string {
	cmd := append(p.docker(), "compose")
	if p.Name != "" {
		cmd = append(cmd, "-p", p.Name)
	}
	if len(p.Files) > 0 {
		cmd = append(cmd, "--project-directory", p.Dir)
		for _, f := range p.Files {
			cmd = append(cmd, "-f", f)
		}
	}
	return append(cmd, args...)
}

func readScript(p Place) string {
	section := func(name string) string { return "printf '\\n" + mark + name + "\\n'\n" }
	bare := append(p.docker(), "compose", "--project-directory", p.Dir, "-f", "-", "config", "--environment")
	return "{\n" + p.enter() +
		section("variables") + quoteAll(p.Compose("config", "--variables", "--format", "json")) + " || exit 1\n" +
		section("model") + quoteAll(p.Compose("config", "--no-interpolate", "--format", "json")) + " || exit 1\n" +
		// The names that have a value, asked with an empty project: with the real
		// one, compose stops at a missing ${NAME:?}. A reference to 1Password is
		// not a value yet.
		section("set") + "printf 'name: merry\\nservices: {}\\n' | " + quoteAll(bare) +
		` 2>/dev/null | sed -n -e '/^[A-Za-z_][A-Za-z0-9_]*=op:\/\//d' -e 's/^\([A-Za-z_][A-Za-z0-9_]*\)=..*$/\1/p'` + "\n" +
		section("tools") + "for t in pass op direnv gh; do command -v \"$t\" >/dev/null 2>&1 && echo \"$t\"; done\n" +
		section("pass") + `store="${PASSWORD_STORE_DIR:-$HOME/.password-store}"` + "\n" +
		`command -v pass >/dev/null 2>&1 && [ -d "$store" ] && (cd "$store" && find -L . -name '*.gpg' -type f | sed -e 's/^\.\///' -e 's/\.gpg$//' | sort | head -n 2000)` + "\n" +
		section("op") + `grep -lE "^[[:space:]]*(export[[:space:]]+)?[A-Za-z_][A-Za-z0-9_]*=[\"']?op://" .env .env.* *.env 2>/dev/null | sort -u` + "\n" +
		section("envrc") + "[ -f .envrc ] && echo yes\nexit 0\n} </dev/null\n"
}

// The scripts exit with 83 or 84, which docker compose does not use.
//
// check runs after Config.With has set its variables.
func check() string {
	return `need=$1; shift; none=
for n in $need; do eval "v=\${$n-}"; case "$v" in ""|op://*) none="$none $n";; esac; done
v=
if [ -n "$none" ]; then
  echo "merry: ` + i18n.T("値のない環境変数があります:", "Environment variables without a value:") + `$none" >&2
  [ "$STRICT" = no ] || exit 83
fi
exec "$@"`
}

// runScript gets the values and runs cmd with them. need are the variables that
// must have a value by then.
func runScript(p Place, c Config, names, need, cmd []string, strict bool) string {
	var b strings.Builder
	b.WriteString("{\n" + p.enter())
	b.WriteString(`cr=$(printf '\r')
get() {
  v=$(sh -c "$2") || { echo "merry: ` + i18n.T("$1 の値を取り出せませんでした", "Could not get the value of $1") + `: $2" >&2; exit 84; }
  v=${v%"$cr"}
  [ -n "$v" ] || { echo "merry: ` + i18n.T("$1 の値が空でした", "The value of $1 was empty") + `: $2" >&2; exit 84; }
  export "$1=$v"
}
`)
	for _, n := range names {
		if s := c.Vars[n]; s.Command != "" {
			b.WriteString("get " + quote(n) + " " + quote(s.Command) + "\n")
		}
	}
	inner := "STRICT=yes\n" + check()
	if !strict {
		inner = "STRICT=no\n" + check()
	}
	run := append([]string{"sh", "-c", inner, "merry", strings.Join(need, " ")}, cmd...)
	if c.With != "" {
		b.WriteString("exec sh -c " + quote(c.With+` "$@"`) + " merry " + quoteAll(run) + "\n}")
	} else {
		b.WriteString("exec " + quoteAll(run) + "\n}")
	}
	return b.String()
}

// Script returns the script that runs cmd with the variables of the project.
// The variables in skip may stay without a value. strict stops before cmd when
// another one has none.
func Script(p Place, c Config, v View, skip []string, strict bool, cmd ...string) string {
	var need []string
	for _, n := range v.names(Missing, With) {
		if !slices.Contains(skip, n) {
			need = append(need, n)
		}
	}
	return runScript(p, c, v.names(Command), need, cmd, strict)
}

// Run runs cmd without a terminal.
func Run(ctx context.Context, p Place, c Config, v View, cmd ...string) error {
	// Without a terminal, a program must not ask for a passphrase in the one
	// that merry was started from.
	_, err := p.Shell(ctx, "unset GPG_TTY\n"+Script(p, c, v, nil, true, cmd...)+" </dev/null\n")
	return err
}

// Try is the result of trying a command that prints a value.
type Try struct {
	OK bool `json:"ok"`
	// Unknown: there is no such command, so it cannot be right.
	Unknown bool `json:"unknown"`
	// Message explains a failure, or warns. It never holds the value.
	Message string `json:"message"`
}

// TryCommand runs a command that should print a value.
func TryCommand(ctx context.Context, p Place, command string) (Try, error) {
	// What the command writes to standard error is shown.
	in, out := "", "}\n"
	if !p.Terminal {
		in, out = "unset GPG_TTY\n", "} </dev/null\n"
	}
	script := "{\n" + in + p.enter() + "exec 3>&1\nv=$(sh -c " + quote(command) + " 2>&3); rc=$?\n" +
		`n=$(printf '%s\n' "$v" | wc -l); [ -n "$v" ] || n=0` + "\nprintf '\\n" + mark + "%s %s\\n' \"$rc\" \"$n\"\n" + out
	out, err := p.Shell(ctx, script)
	if err != nil {
		return Try{}, err
	}
	i := strings.LastIndex(out, "\n"+mark)
	if i < 0 {
		return Try{}, errors.New(i18n.T("コマンドの結果を読めませんでした", "Could not read the result of the command"))
	}
	said := strings.TrimSpace(out[:i])
	f := strings.Fields(out[i+1+len(mark):])
	if len(f) != 2 {
		return Try{}, errors.New(i18n.T("コマンドの結果を読めませんでした", "Could not read the result of the command"))
	}
	count, _ := strconv.Atoi(f[1])
	switch {
	case f[0] == "127" || f[0] == "126":
		return Try{Unknown: true, Message: strings.TrimSpace(i18n.T("実行できないコマンドです。値そのものではなく、値を出すコマンドを指定してください。\n", "This command cannot be run. Give a command that prints the value, not the value itself.\n") + said)}, nil
	case f[0] != "0":
		return Try{Message: strings.TrimSpace(fmt.Sprintf(i18n.T("値を取り出せませんでした(終了コード %s)。\n%s", "Could not get the value (exit code %s).\n%s"), f[0], said))}, nil
	case count == 0:
		return Try{Message: i18n.T("コマンドは成功しましたが、値が空でした。", "The command succeeded, but the value was empty.")}, nil
	case count > 1:
		return Try{OK: true, Message: fmt.Sprintf(i18n.T("値を取り出せました。%d 行あります。1行目だけを使うときは、うしろに | head -n 1 を付けてください。", "Got the value. It has %d lines. To use only the first one, add | head -n 1 at the end."), count)}, nil
	}
	return Try{OK: true, Message: i18n.T("値を取り出せました。", "Got the value.")}, nil
}
