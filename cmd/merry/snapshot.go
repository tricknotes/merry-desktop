package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/tricknotes/merry-desktop/internal/i18n"
	"github.com/tricknotes/merry-desktop/internal/inventory"
	"github.com/tricknotes/merry-desktop/internal/snapshots"
)

var snapshotUsage = i18n.Lazy(`使い方: merry snapshot [オプション] <操作>

  (なし)           保存したデータの一覧
  save [名前]      いまのボリュームの中身を保存する(名前を省くと、いまの日時)
  restore 名前     保存した時点に戻す。いまの中身は、先に「巻き戻す前」として保存する
  restore -latest  最後に自分で保存した時点に戻す
  remove 名前      保存したデータを削除する
  -all             すべてのプロジェクトの保存を、ID つきで表示する
  -all remove ID   もうないプロジェクトの保存も削除する

対象は、Compose ファイルで名前を付けたボリュームです。その間、ボリュームを使うサービスは止まります。
同じリポジトリのほかの worktree で保存したものも使えます。

`, `usage: merry snapshot [options] <operation>

  (none)           list the saved data
  save [NAME]      save what is in the volumes now (default name: the current time)
  restore NAME     go back to that data; what is there now is first saved as "Before restore"
  restore -latest  go back to the last data you saved yourself
  remove NAME      remove saved data
  -all             list the snapshots of all projects, with their IDs
  -all remove ID   remove a snapshot, also of a project that is gone

It covers volumes named in the Compose file. Services that use them stop meanwhile.
Data saved in another worktree of the same repository can be used too.

`)

// snapshot saves the data of a project and goes back to it (F-44).
func (a *app) snapshot(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("snapshot", flag.ContinueOnError)
	name := fs.String("project", "", i18n.T("`プロジェクト`(省くと、いまのフォルダのもの)", "`project` (default: the one of the current folder)"))
	asJSON := fs.Bool("json", false, i18n.T("一覧を JSON で出力する", "print the list as JSON"))
	all := fs.Bool("all", false, i18n.T("プロジェクトによらず、すべての保存を扱う", "work on the snapshots of all projects"))
	latest := fs.Bool("latest", false, i18n.T("restore で、最後に自分で保存したものを使う", "with restore: use the last snapshot you saved yourself"))
	volumes := fs.String("volumes", "", i18n.T("save で保存する`ボリューム`をコンマで区切って選ぶ", "with save: the `volumes` to save, separated by commas"))
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), snapshotUsage)
		fs.PrintDefaults()
	}
	words, err := parseMixed(fs, args)
	if err != nil {
		return err
	}
	op, target := "", ""
	switch len(words) {
	case 2:
		op, target = words[0], words[1]
	case 1:
		op = words[0]
	case 0:
	default:
		return fmt.Errorf(i18n.T("余分な引数があります: %s", "Unexpected arguments: %s"), strings.Join(words[2:], " "))
	}
	if *all && a.board.Snapshots == nil {
		return errors.New(i18n.T("データの保存先がありません", "There is no place to save data"))
	}
	if op == "" && *all {
		return a.allSnapshots(*asJSON)
	}
	if (op == "remove" || (op == "restore" && !*latest)) && target == "" {
		return errors.New(i18n.T("名前を指定してください(merry snapshot で一覧を表示します)", "Give a name (merry snapshot lists them)"))
	}
	if !slices.Contains([]string{"", "save", "restore", "remove"}, op) {
		return fmt.Errorf(i18n.T("%q という操作はありません\n\n%s", "There is no operation %q\n\n%s"), op, snapshotUsage)
	}
	if *all { // also when the project is gone
		if op != "remove" {
			return errors.New(i18n.T("-all は、一覧か remove に付けます", "-all goes with the list or with remove"))
		}
		return a.removeByID(target)
	}
	p, err := a.project(ctx, *name)
	if err != nil {
		return err
	}
	tell := func(s inventory.SnapshotStep) {
		if s.Bytes == 0 {
			fmt.Fprintln(os.Stderr, s.Text+"…")
		}
	}
	if op == "save" {
		var picked []string
		if *volumes != "" {
			picked = strings.Split(*volumes, ",")
		}
		s, err := a.board.SaveSnapshot(ctx, p.Name, target, picked, tell)
		if err != nil {
			return err
		}
		fmt.Fprintf(a.out, i18n.T("「%s」として保存しました(%s)。戻すには: merry snapshot restore %s\n", "Saved as \"%s\" (%s). To go back: merry snapshot restore %s\n"), s.Name, formatSize(s.Size()), shellWord(s.Name))
		return nil
	}
	d, err := a.board.ProjectData(ctx, p.Name)
	if err != nil {
		return err
	}
	if op == "" {
		if *asJSON {
			return writeJSON(a.out, d)
		}
		a.printSnapshots(p, d)
		return nil
	}
	// Each worktree has its own automatic one: look at those of this one first.
	slices.SortStableFunc(d.Snapshots, func(x, y inventory.SavedSnapshot) int {
		return btoi(y.Auto && y.Project == p.Name) - btoi(x.Auto && x.Project == p.Name)
	})
	i := slices.IndexFunc(d.Snapshots, func(s inventory.SavedSnapshot) bool {
		if *latest && target == "" {
			return !s.Auto && s.Usable
		}
		return s.Name == target || s.ID == target
	})
	if i < 0 {
		return errors.New(i18n.T("その保存はありません(merry snapshot で一覧を表示します)", "There is no such snapshot (merry snapshot lists them)"))
	}
	s := d.Snapshots[i]
	if op == "remove" {
		if err := a.board.RemoveSnapshot(ctx, p.Name, s.ID); err != nil {
			return err
		}
		fmt.Fprintf(a.out, i18n.T("「%s」を削除しました。\n", "Removed \"%s\".\n"), s.Name)
		return nil
	}
	for _, w := range s.Warnings {
		fmt.Fprintln(os.Stderr, "!", w)
	}
	if err := a.board.RestoreSnapshot(ctx, p.Name, s.ID, tell); err != nil {
		return err
	}
	fmt.Fprintf(a.out, i18n.T("%s を「%s」の時点に戻しました。直前のデータは「巻き戻す前」に残っています。\n", "%s is back at \"%s\". The data from just before is in \"Before restore\".\n"), p.Name, s.Name)
	return nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// parseMixed parses options before, between and after the other words.
func parseMixed(fs *flag.FlagSet, args []string) (words []string, err error) {
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return words, nil
		}
		words, args = append(words, fs.Arg(0)), fs.Args()[1:]
	}
}

func (a *app) printSnapshots(p inventory.Project, d inventory.ProjectData) {
	if len(d.Volumes) == 0 {
		fmt.Fprintf(a.out, i18n.T("%s には、保存できるボリュームがありません(Compose ファイルで名前を付けたものが対象です)。\n", "%s has no volumes that can be saved (only volumes named in the Compose file can).\n"), p.Name)
	} else {
		var names []string
		for _, v := range d.Volumes {
			names = append(names, v.Short)
		}
		fmt.Fprintf(a.out, i18n.T("%s のボリューム: %s\n", "Volumes of %s: %s\n"), p.Name, strings.Join(names, ", "))
	}
	if len(d.Snapshots) == 0 {
		fmt.Fprintln(a.out, i18n.T("保存したデータはありません。merry snapshot save で保存します。", "Nothing is saved yet. merry snapshot save does it."))
	}
	for _, s := range d.Snapshots {
		from := ""
		if s.Project != p.Name {
			from = i18n.T("、"+s.Project+" で保存", ", saved in "+s.Project)
		}
		fmt.Fprintf(a.out, "%s  %s  %s%s\n", s.Created.Local().Format(time.DateTime), s.Name, formatSize(s.Size), i18n.Paren(volumeNames(s.Snapshot)+from))
		for _, w := range s.Warnings {
			fmt.Fprintf(a.out, "    ! %s\n", w)
		}
	}
}

func volumeNames(s snapshots.Snapshot) string {
	names := make([]string, len(s.Volumes))
	for i, v := range s.Volumes {
		names[i] = v.Short
	}
	return strings.Join(names, ", ")
}

func (a *app) allSnapshots(asJSON bool) error {
	all, err := a.board.Snapshots.All()
	if err != nil {
		return err
	}
	if asJSON {
		return writeJSON(a.out, all)
	}
	fmt.Fprintf(a.out, i18n.T("置き場所: %s\n", "Stored in: %s\n"), a.board.Snapshots.Dir)
	for _, s := range all {
		fmt.Fprintf(a.out, "%s  %s  %s  %s%s\n    ID: %s\n", s.Created.Local().Format(time.DateTime), s.Project, s.Name, formatSize(s.Size()), i18n.Paren(volumeNames(s)), s.ID)
	}
	return nil
}

func (a *app) removeByID(id string) error {
	all, err := a.board.Snapshots.All()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(s snapshots.Snapshot) bool { return s.ID == id })
	if i < 0 {
		return errors.New(i18n.T("その ID の保存はありません(merry snapshot -all で一覧を表示します)", "There is no snapshot with this ID (merry snapshot -all lists them)"))
	}
	if err := a.board.Snapshots.Remove(all[i]); err != nil {
		return err
	}
	fmt.Fprintf(a.out, i18n.T("%s の「%s」を削除しました。\n", "%s: removed \"%s\".\n"), all[i].Project, all[i].Name)
	return nil
}
