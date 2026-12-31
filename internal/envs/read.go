package envs

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// State says where the value of a variable comes from.
type State string

const (
	Set      State = "set"      // the environment or a .env file
	Default  State = "default"  // the Compose file has a default
	Command  State = "command"  // a command the user chose
	With     State = "with"     // expected from Config.With; known at the start
	Optional State = "optional" // the user said it is not needed
	Missing  State = "missing"
	// Unused: only services that are not to be started use it.
	Unused State = "unused"
)

// Variable is a variable the Compose files use. It never holds the value.
type Variable struct {
	Name     string   `json:"name"`
	State    State    `json:"state"`
	Services []string `json:"services"`
	// Required: docker compose refuses to start without it (${NAME:?...}).
	Required bool `json:"required"`
	// BuildOnly: only the builds of the services use it.
	BuildOnly bool `json:"buildOnly"`
	// Later: it has no value, but the containers there are do not lack it. It
	// is needed to make them again.
	Later   bool   `json:"later"`
	Command string `json:"command"`
	// Suggestions are commands that look right for this variable.
	Suggestions []string `json:"suggestions"`
}

// View is what the user sees about the variables of a project.
type View struct {
	With            string     `json:"with"`
	WithSuggestions []string   `json:"withSuggestions"`
	Variables       []Variable `json:"variables"`
	// Commands completes what the user types.
	Commands []string `json:"commands"`
}

// Missing returns the names without a value.
func (v View) Missing() []string { return v.names(Missing) }

func (v View) names(states ...State) []string {
	var out []string
	for _, x := range v.Variables {
		if slices.Contains(states, x.State) {
			out = append(out, x.Name)
		}
	}
	return out
}

// Place is a Compose project and where its commands run.
type Place struct {
	// Key names the project in the Store. Worktrees of a repository share it.
	Key string
	Dir string
	// Name is the Compose project name, "" to let docker compose choose.
	Name  string
	Files []string // "" to let docker compose look in Dir
	// Context is the docker context to use, Host a DOCKER_HOST; "" for the usual.
	Context, Host string
	// Terminal: the user's commands may use the terminal, for a passphrase.
	Terminal bool
	// Shell runs a POSIX shell script and returns its standard output.
	Shell func(ctx context.Context, script string) (string, error)
}

// Read finds the variables of a project and where they get their value. It
// runs none of the user's commands.
func Read(ctx context.Context, p Place, c Config) (View, error) {
	out, err := p.Shell(ctx, readScript(p))
	if err != nil {
		return View{}, fmt.Errorf(i18n.T("Compose ファイルを読めませんでした: %w", "Could not read the Compose files: %w"), err)
	}
	return parse(out, p, c)
}

type use struct {
	services   []string
	required   bool
	hasDefault bool
	buildOnly  bool
}

func parse(out string, p Place, c Config) (View, error) {
	part := sections(out)
	var declared map[string]struct {
		DefaultValue, PresenceValue string
		Required                    bool
	}
	if s := strings.TrimSpace(part["variables"]); s != "" {
		if err := json.Unmarshal([]byte(s), &declared); err != nil {
			return View{}, fmt.Errorf("read the variables: %w", err)
		}
	}
	var model struct {
		Services map[string]json.RawMessage `json:"services"`
	}
	if err := json.Unmarshal([]byte(part["model"]), &model); err != nil {
		return View{}, fmt.Errorf("read the Compose configuration: %w", err)
	}
	uses := scan(model.Services)
	for name, d := range declared {
		u := uses[name]
		if u == nil {
			u = &use{services: []string{}}
			uses[name] = u
		}
		u.required = d.Required
		u.hasDefault = u.hasDefault || d.DefaultValue != "" || d.PresenceValue != ""
	}

	set := lines(part["set"])
	tools := lines(part["tools"])
	entries := lines(part["pass"])
	v := View{With: c.With, WithSuggestions: suggestWith(lines(part["op"]), tools, len(lines(part["envrc"])) > 0),
		Variables: []Variable{}, Commands: []string{}}
	for _, e := range entries {
		v.Commands = append(v.Commands, passCommand(e))
	}
	for name, u := range uses {
		x := Variable{Name: name, Services: u.services, Required: u.required, BuildOnly: u.buildOnly, Command: c.Vars[name].Command, Suggestions: []string{}}
		switch {
		case x.Command != "":
			x.State = Command
		case slices.Contains(set, name):
			x.State = Set
		case c.Vars[name].Optional && !u.required:
			x.State = Optional
		case u.hasDefault:
			x.State = Default
		case c.With != "":
			x.State = With
		default:
			x.State = Missing
		}
		if x.State == Missing || x.State == Optional {
			x.Suggestions = suggest(name, p.Dir, entries, tools)
		}
		v.Variables = append(v.Variables, x)
	}
	sort.Slice(v.Variables, func(i, j int) bool { return v.Variables[i].Name < v.Variables[j].Name })
	return v, nil
}

// reference matches $$ (an escaped $), $NAME, ${NAME} and ${NAME-default}.
var reference = regexp.MustCompile(`\$(?:\$|\{?([A-Za-z_][A-Za-z0-9_]*)(:?[-+])?)`)

// scan finds which services use a variable: in ${NAME}, or by naming it in
// `environment` without a value.
func scan(services map[string]json.RawMessage) map[string]*use {
	uses := map[string]*use{}
	add := func(name, service string, hasDefault, build bool) {
		u := uses[name]
		if u == nil {
			u = &use{hasDefault: true, buildOnly: true}
			uses[name] = u
		}
		u.hasDefault = u.hasDefault && hasDefault // one use without is enough
		u.buildOnly = u.buildOnly && build
		if !slices.Contains(u.services, service) {
			u.services = append(u.services, service)
			sort.Strings(u.services)
		}
	}
	for service, raw := range services {
		var parts map[string]json.RawMessage
		if json.Unmarshal(raw, &parts) != nil {
			continue
		}
		for key, part := range parts {
			for _, m := range reference.FindAllStringSubmatch(string(part), -1) {
				if m[1] != "" {
					add(m[1], service, m[2] != "", key == "build")
				}
			}
		}
		var s struct {
			Environment json.RawMessage `json:"environment"`
		}
		if json.Unmarshal(raw, &s) != nil {
			continue
		}
		var list []string
		var table map[string]any
		if json.Unmarshal(s.Environment, &list) == nil {
			for _, e := range list {
				if ValidName(e) {
					add(e, service, false, false)
				}
			}
		} else if json.Unmarshal(s.Environment, &table) == nil {
			for name, value := range table {
				if value == nil && ValidName(name) {
					add(name, service, false, false)
				}
			}
		}
	}
	return uses
}

func suggestWith(opFiles, tools []string, envrc bool) []string {
	out := []string{}
	if slices.Contains(tools, "op") {
		for _, f := range opFiles {
			out = append(out, "op run --env-file="+quote(f)+" --")
		}
	}
	if envrc && slices.Contains(tools, "direnv") {
		out = append(out, "direnv exec .")
	}
	return out
}

func passCommand(entry string) string { return "pass show " + quote(entry) }

// suggest looks for commands that may print the value. Only names are
// compared, so any layout of the password store works.
func suggest(name, dir string, entries, tools []string) []string {
	out := []string{}
	switch {
	case name == "UID":
		out = append(out, "id -u")
	case name == "GID":
		out = append(out, "id -g")
	case (name == "GITHUB_TOKEN" || name == "GH_TOKEN") && slices.Contains(tools, "gh"):
		out = append(out, "gh auth token")
	}
	want := normalize(name)
	project := normalize(dir[strings.LastIndexAny(dir, `/\`)+1:])
	near, far := []string{}, []string{}
	for _, e := range entries {
		n := normalize(e)
		if n != want && !strings.HasSuffix(n, "_"+want) {
			continue
		}
		if project != "" && strings.Contains(n, project) {
			near = append(near, passCommand(e))
		} else {
			far = append(far, passCommand(e))
		}
	}
	out = append(append(near, far...), out...)
	return out[:min(len(out), 5)]
}

var notWord = regexp.MustCompile(`[^A-Z0-9]+`)

func normalize(s string) string {
	return strings.Trim(notWord.ReplaceAllString(strings.ToUpper(s), "_"), "_")
}

func lines(s string) []string {
	var out []string
	for l := range strings.Lines(s) {
		if l = strings.TrimRight(l, "\r\n"); l != "" {
			out = append(out, l)
		}
	}
	return out
}
