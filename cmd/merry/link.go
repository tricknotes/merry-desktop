package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/tricknotes/merry-desktop/internal/envs"
	"github.com/tricknotes/merry-desktop/internal/host"
	"github.com/tricknotes/merry-desktop/internal/i18n"
	"github.com/tricknotes/merry-desktop/internal/inventory"
)

// link shows or changes which project needs which (F-41).
func (a *app) link(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("link", flag.ContinueOnError)
	remove := fs.Bool("remove", false, i18n.T("つながりを消す", "remove a link"))
	asJSON := fs.Bool("json", false, i18n.T("JSON で出力する", "print JSON"))
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), i18n.T(`使い方: merry link                  つながりを表示する
        merry link portal idp       portal は idp を使う、と覚える
        merry link -remove portal idp

つないだプロジェクトは、merry up のときに先に起動します。リポジトリには何も書きません。
`, `usage: merry link                  list the links
       merry link portal idp       remember that portal uses idp
       merry link -remove portal idp

merry up starts linked projects first. Nothing is written to the repositories.
`))
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	switch {
	case fs.NArg() == 2 && *remove:
		links, err := a.board.ProjectLinks(ctx)
		if err != nil {
			return err
		}
		if !slices.Contains(links, inventory.Link{From: fs.Arg(0), To: fs.Arg(1)}) {
			return fmt.Errorf(i18n.T("%s から %s へのつながりはありません(merry link で一覧を表示します)", "There is no link from %s to %s (merry link lists them)"), fs.Arg(0), fs.Arg(1))
		}
		if err := a.board.Unlink(ctx, fs.Arg(0), fs.Arg(1)); err != nil {
			return err
		}
		fmt.Fprintf(a.out, i18n.T("%s から %s へのつながりを消しました。\n", "Removed the link from %s to %s.\n"), fs.Arg(0), fs.Arg(1))
		return nil
	case fs.NArg() == 2:
		if err := a.board.Link(ctx, fs.Arg(0), fs.Arg(1)); err != nil {
			return err
		}
		links, err := a.board.ProjectLinks(ctx)
		if err != nil {
			return err
		}
		if !slices.Contains(inventory.Ordering(links), inventory.Link{From: fs.Arg(0), To: fs.Arg(1)}) {
			fmt.Fprintf(a.out, i18n.T("%s も %s を使うので、このつながりは起動の順番には使いません。\n", "%s also uses %s, so this link does not decide which starts first.\n"), fs.Arg(1), fs.Arg(0))
			return nil
		}
		fmt.Fprintf(a.out, i18n.T("%s を起動するとき(merry up)は、先に %s を起動します。\n", "When %s starts (merry up), %s starts first.\n"), fs.Arg(0), fs.Arg(1))
		return nil
	case fs.NArg() != 0 || *remove:
		return errors.New(i18n.T("プロジェクトを2つ指定してください(例: merry link portal idp)", "Give two projects (for example: merry link portal idp)"))
	}
	links, err := a.board.ProjectLinks(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(a.out, append([]inventory.Link{}, links...))
	}
	if len(links) == 0 {
		fmt.Fprintln(a.out, i18n.T("つながりはありません。merry link portal idp で「portal は idp を使う」と覚えます。", "There are no links. merry link portal idp remembers that portal uses idp."))
	}
	ordering := inventory.Ordering(links)
	for _, l := range links {
		note := ""
		if !slices.Contains(ordering, l) {
			note = i18n.T("(互いに使うので、起動の順番には使いません)", " (they use each other, so this does not decide which starts first)")
		}
		fmt.Fprintf(a.out, "%s → %s%s\n", l.From, l.To, note)
	}
	snap, err := a.board.Load(ctx)
	if err != nil {
		return err
	}
	for i, b := range snap.Bridges {
		if i == 0 {
			fmt.Fprintln(a.out, i18n.T("\nプロジェクトをまたぐコンテナ:", "\nContainers shared between projects:"))
		}
		fmt.Fprintf(a.out, "%s  %s: %s\n", marks[b.Health], b.Container, strings.Join(b.Projects, i18n.T("、", ", ")))
	}
	return nil
}

// declared is what docker compose says about a project of the current folder.
type declared struct {
	name     string
	services []inventory.Declared
}

// output runs a command in the folder of the project.
func output(ctx context.Context, p envs.Place, cmd []string) (string, error) {
	words := make([]string, len(cmd))
	for i, w := range cmd {
		words[i] = shellWord(w)
	}
	return p.Shell(ctx, "cd "+shellWord(p.Dir)+" && exec "+strings.Join(words, " ")+" </dev/null")
}

// identify asks docker compose for the name of the project. ok is false if
// that fails, or if the board looks at another engine than docker does here.
func (a *app) identify(ctx context.Context, p envs.Place) (d declared, ok bool) {
	id, err := output(ctx, p, []string{"docker", "info", "--format", "{{.ID}}"})
	if err != nil || strings.TrimSpace(id) != a.board.Engine(ctx).ID {
		return d, false
	}
	out, err := output(ctx, p, p.Compose("config", "--no-interpolate", "--format", "json"))
	if err != nil {
		return d, false
	}
	d.name, d.services, err = inventory.ParseProject([]byte(out))
	return d, err == nil && d.name != ""
}

// startNeeds starts the projects that the one of this folder is linked to.
func (a *app) startNeeds(ctx context.Context, p envs.Place) error {
	links, err := a.board.ProjectLinks(ctx)
	if err != nil || len(links) == 0 {
		return nil // docker compose says what is wrong with the engine
	}
	d, ok := a.identify(ctx, p)
	if !ok {
		return nil
	}
	order := inventory.StartOrder(links, d.name)
	starter := host.Starter{Board: a.board, Envs: a.envs}
	return starter.Start(ctx, order[:len(order)-1], func(s string) { fmt.Fprintln(os.Stderr, s) })
}

// explainUp says, after docker compose failed, who has the ports and names it
// needs (F-40). The error itself went to the terminal. It reports whether it
// found a reason.
func (a *app) explainUp(ctx context.Context, p envs.Place) bool {
	d, ok := a.identify(ctx, p)
	if !ok {
		return false
	}
	snap, err := a.board.Load(ctx)
	if err != nil {
		return false
	}
	found := inventory.NameConflicts(snap, d.name, d.services)
	for _, q := range snap.Projects {
		if q.Name == d.name {
			found = append(found, q.Conflicts()...)
		}
	}
	said := map[string]bool{}
	for _, c := range found {
		if r := c.Reason(); !said[r] {
			if len(said) == 0 { // stands out below the output of docker compose
				fmt.Fprintln(os.Stderr, i18n.T("\n✗ 起動できなかった理由:", "\n✗ Why it could not start:"))
			}
			said[r] = true
			fmt.Fprintln(os.Stderr, "  "+r)
		}
	}
	return len(said) > 0
}
