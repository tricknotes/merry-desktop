// Command merry shows and cleans up Docker and Docker Compose resources from
// a terminal: it opens the app's main window in a browser (ui), and prints the
// same findings as text or JSON (status, clean), also for scripts and agents.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/tricknotes/merry-desktop/internal/appinfo"
	"github.com/tricknotes/merry-desktop/internal/host"
	"github.com/tricknotes/merry-desktop/internal/i18n"
	"github.com/tricknotes/merry-desktop/internal/inventory"
	"github.com/tricknotes/merry-desktop/internal/language"
	"github.com/tricknotes/merry-desktop/internal/settings"
)

var usage = i18n.Lazy(`使い方: merry <コマンド> [オプション]

  ui       画面をブラウザで開く
  status   プロジェクトの状態を表示する
  up       足りない環境変数を確かめ、値を渡して docker compose up する
  rebuild  サービスのイメージをビルドし直し、そのコンテナだけを入れ替える
  wait     準備が終わるまで待つ。失敗が確かになったら、理由を表示して終わる
  why      動かないサービスの理由を、ログや足りない環境変数とともに表示する
  builds   ビルドの履歴と、失敗した行、時間のかかった段階を表示する
  shell    コンテナの中でシェルかコマンドを動かす
  snapshot ボリュームのデータを保存し、その時点に戻す
  env      環境変数の一覧と、値の取り出し方の設定
  link     別のリポジトリのプロジェクトを使うことを覚え、先に起動する
  clean    不要なものを表示し、-yes をつけると削除する
  lang     表示する言語を確かめる、変える
  version  バージョンを表示する

例
  merry status shop                 shop のサービスをすべて表示する
  merry up                          このフォルダの Compose プロジェクトを起動する
  merry up && merry wait            起動し、準備が終わるまで待つ
  merry rebuild api                 api だけをビルドし直して入れ替える
  merry builds -failed              最後に失敗したビルドの、失敗した行と出力を表示する
  merry shell api                   api のコンテナでシェルを開く
  merry shell db -- psql -U postgres
                                    db のコンテナでコマンドを動かす
  merry snapshot save 移行前        ボリュームのデータを保存する(merry snapshot restore 移行前 で戻す)
  merry env set DB_PASSWORD 'pass show shop/db'
                                    値を出すコマンドを決める(値は保存しない)
  merry link portal idp             portal の merry up で、先に idp を起動する
  merry clean                       不要なものを表示する(消さない)
  merry clean -gone -yes            フォルダがなくなったプロジェクトのものだけを消す
  merry clean -project shop -stop   shop のコンテナやボリュームを表示する(-yes で停止して削除)

オプションは merry <コマンド> -h で表示します。status、wait、why、builds、snapshot、env、link、clean は -json で JSON を出力します。
wait と why は、プロジェクト名を省くと、いまのフォルダのものを使います。
wait の終了コードは、準備ができたら 0、失敗したら 1、時間切れなら 124 です。
`, `usage: merry <command> [options]

  ui       open the window in a browser
  status   show the state of the projects
  up       check for missing environment variables, pass the values and run docker compose up
  rebuild  build the image of a service again and replace only its containers
  wait     wait until everything is ready; if a failure is certain, say why and stop
  why      say why services do not work, with logs and missing environment variables
  builds   show the build history, failed lines and slow steps
  shell    run a shell or a command in a container
  snapshot save the data in volumes and go back to it
  env      list the environment variables and set where the values come from
  link     remember that a project uses one of another repository, and start that first
  clean    list unused resources; -yes removes them
  lang     show or change the language
  version  show the version

examples
  merry status shop                 show all services of shop
  merry up                          start the Compose project of this folder
  merry up && merry wait            start it and wait until it is ready
  merry rebuild api                 build and replace only api
  merry builds -failed              show the failed line and the output of the last failed build
  merry shell api                   open a shell in the container of api
  merry shell db -- psql -U postgres
                                    run a command in the container of db
  merry snapshot save before-migration
                                    save the data in the volumes (merry snapshot restore before-migration goes back)
  merry env set DB_PASSWORD 'pass show shop/db'
                                    choose the command that prints a value (the value is not stored)
  merry link portal idp             merry up of portal starts idp first
  merry clean                       list unused resources (removes nothing)
  merry clean -gone -yes            remove only what belongs to projects whose folder is gone
  merry clean -project shop -stop   list the containers, volumes and so on of shop (-yes stops and removes them)

merry <command> -h shows the options. status, wait, why, builds, snapshot, env, link and clean print JSON with -json.
Without a project name, wait and why use the one of the current folder.
wait exits with 0 when everything is ready, 1 on a failure and 124 when the time is up.
`)

// app is what the commands share.
type app struct {
	board *inventory.Manager
	envs  *host.Envs
	store *settings.Store
	out   io.Writer
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		var code exitCode
		if errors.As(err, &code) {
			os.Exit(int(code)) // the command has said why
		}
		fmt.Fprintln(os.Stderr, "merry:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	configDir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	// The same files as the app, so that both know the same projects.
	dir := filepath.Join(configDir, appinfo.ID)
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	store := &settings.Store{Path: filepath.Join(dir, "settings.json")}
	saved, err := store.Load()
	language.Use(saved.Language)
	options := host.Options{DataDir: dir, OwnVM: appinfo.EngineName, Log: log}
	a := &app{
		board: host.NewManager(options),
		envs:  host.NewEnvs(options),
		store: store,
		out:   os.Stdout,
	}
	if err == nil {
		a.board.Prefer(saved.Endpoint)
	}

	if len(args) == 0 {
		fmt.Print(usage)
		return nil
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "ui":
		return a.ui(ctx, args)
	case "status":
		return a.status(ctx, args)
	case "up":
		return a.up(ctx, args)
	case "rebuild":
		return a.rebuild(ctx, args)
	case "wait":
		return a.wait(ctx, args)
	case "why":
		return a.why(ctx, args)
	case "builds":
		return a.builds(ctx, args)
	case "shell":
		return a.shell(ctx, args)
	case "snapshot":
		return a.snapshot(ctx, args)
	case "env":
		return a.env(ctx, args)
	case "link":
		return a.link(ctx, args)
	case "clean":
		return a.clean(ctx, args)
	case "lang":
		return a.lang(args)
	case "version", "-version", "--version":
		fmt.Println(appinfo.ID, appinfo.FullVersion())
		return nil
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	}
	return fmt.Errorf(i18n.T("%q というコマンドはありません\n\n%s", "There is no command %q\n\n%s"), cmd, usage)
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
