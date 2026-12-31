package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/tricknotes/merry-desktop/internal/envs"
	"github.com/tricknotes/merry-desktop/internal/host"
)

const rebuildUsage = `使い方: merry rebuild [-f ファイル] [-fresh-volumes] サービス...

サービスのイメージをビルドし直し、そのサービスのコンテナだけを入れ替えます。
ほかのサービスは止めません。ビルドに失敗したときは、いまのコンテナが動き続けます。
環境変数の扱いは merry up と同じです。

  -fresh-volumes   サービスの匿名ボリューム(node_modules など)も新しくする。
                   いまの中身は引き継がない(古いものは merry clean に出る)
`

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
	cmd := p.place.Compose(host.RebuildArgs(services, a.scale(ctx, p.place), fresh)...)
	if err = attached(envs.Script(p.place, p.config, p.view, skip, true, cmd...)); err != nil {
		a.explainUp(ctx, p.place)
	}
	return err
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
			return nil, nil, false, fmt.Errorf("%s というオプションはありません\n\n%s", a, rebuildUsage)
		default:
			services = append(services, a)
		}
		args = args[1:]
	}
	if len(services) == 0 {
		return nil, nil, false, errors.New("作り直すサービスを指定してください(例: merry rebuild api)")
	}
	return files, services, fresh, nil
}

// scale counts the containers of the services in this folder, so that all of
// them come back. Without the board, compose uses the number in the file.
func (a *app) scale(ctx context.Context, place envs.Place) map[string]int {
	d, ok := a.identify(ctx, place)
	if !ok {
		return nil
	}
	p, err := a.board.Project(ctx, d.name)
	if err != nil {
		return nil // nothing was started yet
	}
	return host.Scale(p)
}
