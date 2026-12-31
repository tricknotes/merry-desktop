package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/tricknotes/merry-desktop/internal/envs"
	"github.com/tricknotes/merry-desktop/internal/host"
	"github.com/tricknotes/merry-desktop/internal/i18n"
	"github.com/tricknotes/merry-desktop/internal/inventory"
)

var rebuildUsage = i18n.Lazy(`使い方: merry rebuild [-f ファイル] [-fresh-volumes] サービス...

サービスのイメージをビルドし直し、そのサービスのコンテナだけを入れ替えます。
ほかのサービスは止めません。ビルドに失敗したときは、いまのコンテナが動き続けます。
環境変数の扱いは merry up と同じです。

  -fresh-volumes   サービスの匿名ボリューム(node_modules など)も新しくする。
                   いまの中身は引き継がない(古いものは merry clean に出る)
`, `usage: merry rebuild [-f FILE] [-fresh-volumes] SERVICE...

Builds the images of the services again and replaces only their containers.
Other services keep running. If the build fails, the current containers keep running too.
Environment variables work as in merry up.

  -fresh-volumes   also start with new anonymous volumes (such as node_modules).
                   Their content is not carried over (merry clean lists the old ones)
`)

// rebuild replaces services of the project in this folder (F-42).
func (a *app) rebuild(ctx context.Context, args []string) error {
	if isHelp(args) {
		fmt.Fprint(a.out, rebuildUsage)
		return nil
	}
	files, services, fresh, err := rebuildArgs(args)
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
	before := a.running(ctx, p.place)
	cmd := p.place.Compose(host.RebuildArgs(services, host.Scale(before), fresh)...)
	if err = attached(envs.Script(p.place, p.config, p.view, skip, true, cmd...)); err != nil {
		if s := a.unknown(ctx, p.place, services); s != "" {
			fmt.Fprintf(os.Stderr, i18n.T("\n✗ Compose ファイルに %s というサービスはありません\n", "\n✗ The Compose files have no service %s\n"), s)
		} else if !a.explainUp(ctx, p.place) {
			explainRebuild(os.Stderr, before, a.running(ctx, p.place), services)
		}
	}
	return err
}

// unknown returns the first service that the Compose files do not have, of any
// profile, or "".
func (a *app) unknown(ctx context.Context, p envs.Place, services []string) string {
	out, err := output(ctx, p, p.Compose("--profile", "*", "config", "--no-interpolate", "--services"))
	if err != nil {
		return "" // docker compose has said what is wrong
	}
	known := strings.Fields(out)
	for _, s := range services {
		if !slices.Contains(known, s) {
			return s
		}
	}
	return ""
}

// explainRebuild says what became of the containers when docker compose failed.
func explainRebuild(out io.Writer, before, after inventory.Project, services []string) {
	var kept []string
	for _, s := range services {
		if ids := runningIDs(before, s); len(ids) > 0 && slices.Equal(ids, runningIDs(after, s)) {
			kept = append(kept, s)
		}
	}
	fmt.Fprintln(out, i18n.T("\n✗ 作り直せませんでした。", "\n✗ Could not rebuild."))
	if len(kept) > 0 {
		fmt.Fprintf(out, i18n.T("  %s は、前のコンテナのまま動いています。\n", "  Still running in the previous container: %s\n"), strings.Join(kept, ", "))
	}
	fmt.Fprintln(out, i18n.T("  ビルドの失敗なら、merry builds -failed で失敗した行と出力を見られます。", "  If the build failed, merry builds -failed shows the failed line and the output."))
}

func runningIDs(p inventory.Project, service string) []string {
	var ids []string
	for _, c := range p.Containers() {
		if c.Service == service && c.State == "running" {
			ids = append(ids, c.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

func rebuildArgs(args []string) (files, services []string, fresh bool, err error) {
	for len(args) > 0 {
		var more []string
		if more, args, err = takeFiles(args); err != nil {
			return nil, nil, false, err
		}
		files = append(files, more...)
		if len(args) == 0 {
			break
		}
		switch a := args[0]; {
		case a == "-fresh-volumes" || a == "--fresh-volumes":
			fresh = true
		case strings.HasPrefix(a, "-"):
			return nil, nil, false, fmt.Errorf(i18n.T("%s というオプションはありません\n\n%s", "There is no option %s\n\n%s"), a, rebuildUsage)
		default:
			services = append(services, a)
		}
		args = args[1:]
	}
	if len(services) == 0 {
		return nil, nil, false, errors.New(i18n.T("作り直すサービスを指定してください(例: merry rebuild api)", "Give the services to rebuild (for example: merry rebuild api)"))
	}
	return files, services, fresh, nil
}

// running reads the project of this folder: how many containers must come back,
// and which. It is empty without the board; compose then uses the number in the file.
func (a *app) running(ctx context.Context, place envs.Place) inventory.Project {
	d, ok := a.identify(ctx, place)
	if !ok {
		return inventory.Project{}
	}
	p, err := a.board.Project(ctx, d.name)
	if err != nil {
		return inventory.Project{} // nothing was started yet
	}
	return p
}
