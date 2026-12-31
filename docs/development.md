# 開発環境

ビルドに必要なツール(Go、Node.js、shellcheck)は、ホストに入れずにコンテナで使う。
`compose.yaml` の `builder` サービスが、Linux から Windows 向けの実行ファイルをクロスコンパイルする。

## 使い方

ビルドは、このアプリ自身の VM(開発用 CLI の `merry-dev-engine`)の上で回す。
`merry-dev start` の間は、この WSL ディストリのパスが engine-agent で変換されるので、
`compose.yaml` のバインドマウント(`.:/src`)がそのまま使える。

```bash
# ターミナル A: VM を動かしたままにする(Ctrl+C で終わる)
./bin/merry-dev start
```

```bash
# ターミナル B
export DOCKER_CONTEXT=merry-dev-engine DEV_UID=$(id -u) DEV_GID=$(id -g)
docker compose build builder                # 初回だけ(Go 1.27.4 + Node.js 26.13.1)
docker compose run --rm builder make all    # lint、テスト、ビルド
docker compose run --rm builder make build  # ビルドだけ
```

`merry-dev ui` を使っている間も、同じ VM でビルドできる(`start` の代わりになる)。
`start`、`ui`、`setup` は、1つの VM に対して同時に1つだけ動く(2つ目はロックで止まる)。

最初の `bin/merry-dev` は、ほかの Engine(Rancher Desktop、Colima など)で `make dev` して作る。
そのあとは、上の手順で自分自身を作り直せる。

| ターゲット | 内容 |
| --- | --- |
| `make lint` | シェルスクリプトの shellcheck と `gofmt` |
| `make test` | `internal/` の単体テスト(Linux、`-race` 付き)と、Windows 向けの `go vet` |
| `make test-engine` | 手元の Docker Engine を使うテスト。自分で作ったものだけを消す |
| `make build` | `bin/merry-desktop.exe` を作る |
| `make merry` | `merry` コマンド(手元の OS 向け)を `bin/` に作る |
| `make package` | Windows のインストーラーと zip、`merry` の tar.gz を `dist/` に作る(`makensis` と `zip` が要る) |
| `make package-macos` | `.app` を入れた dmg を `dist/` に作る(macOS の上だけ) |
| `make tidy` | `go mod tidy`(Windows 向けの依存で) |
| `make clean` | ビルド結果を消す |

`cmd/` のアプリ本体は Windows 向けにだけビルドする。Linux 向けの Wails は GTK が必要で、ビルド用イメージに入れていないため。

## 構成

| パス | 中身 |
| --- | --- |
| `cmd/merry-desktop/` | アプリ本体(Wails v3)。ウィンドウ、トレイ、OS ごとのバックエンドの選択 |
| `cmd/merry/` | 同じ中身のコマンド(`ui`、`status`、`up`、`rebuild`、`wait`、`why`、`builds`、`shell`、`snapshot`、`env`、`link`、`clean`、`lang`。F-37〜F-47) |
| `build/package/` | 配布物の作成と、CI での起動確認(`smoke.*`) |
| `cmd/engine-agent/` | VM の中で動く Linux 用の中継。アプリに埋め込み、起動時に VM へ入れる |
| `internal/core/` | OS に依存しないコア。状態、操作の直列化、セットアップ、リソース、ログイン、診断 |
| `internal/dockerapi/` | Docker Engine API の小さなクライアント |
| `internal/endpoint/` | つながるエンジンを探す(context、ソケット、名前付きパイプ、WSL。F-30) |
| `internal/folders/` | プロジェクトのフォルダの有無と git worktree を調べる(F-35) |
| `internal/inventory/` | プロジェクトの組み立て、不要なものの判定、操作とログ(F-31〜F-36) |
| `internal/atomicfile/` | 設定ファイルを一度に置き換える(複数の `merry` が同時に書いても壊れない) |
| `internal/snapshots/` | 保存したボリュームのファイル(F-44)。エンジンとのやりとりは `internal/inventory/snapshots.go` |
| `internal/builds/` | `docker buildx history` の読み取り(F-46) |
| `internal/envs/` | 環境変数の一覧と、値を取り出して docker compose に渡すシェルスクリプト(F-38) |
| `internal/vm/` | `Backend` インターフェースと、任意の追加機能(セットアップ、リソース、診断など) |
| `internal/vm/wsl/` | WSL2 の実装(`wsl.exe`、名前付きパイプ、`.wslconfig`、Windows の CLI と PATH) |
| `internal/vm/stub/` | メモリ上のスタブ(開発とテスト用) |
| `internal/mux/` | 1本の接続の上に複数の接続を流す仕組み(ホスト ⇔ engine-agent) |
| `internal/engineapi/` | Engine API の中継、バインドマウントのパス変換、コンテナへのプロキシの受け渡し |
| `internal/diag/` | 診断レポートの zip と、秘密情報の除去 |
| `internal/settings/`、`internal/applog/` | アプリの設定(JSON)とログファイル |
| `internal/i18n/` | 日英の文言(F-47) |
| `internal/language/` | PC の言語を調べる(F-47) |
| `internal/appinfo/` | アプリ名などの名前 |
| `internal/appservice/` | 画面から呼ぶメソッド。アプリ(Wails)と開発用 UI(HTTP)で共通 |
| `internal/devui/` | 開発用 UI の HTTP サーバー(`merry-dev ui`) |
| `frontend/src/app/growth.ts` | 増え続けるメモリの判定(F-45) |
| `frontend/` | 設定ウィンドウとセットアップウィンドウ(Vite + TypeScript) |

## 機能と実装の対応

| 機能 | 主な実装 |
| --- | --- |
| F-01, F-02 | `internal/core/controller.go`、`cmd/merry-desktop/main.go`(トレイ) |
| F-03 | `internal/vm/wsl/resources.go`、`wslconfig.go` |
| F-04 | `cmd/engine-agent`、`internal/engineapi`、`internal/vm/wsl/endpoint*.go`、`distros.go`、`hostcli*.go` |
| F-05 | `cmd/merry-desktop/main.go`(Wails の Autostart) |
| F-10 | `internal/core/setup.go`、`internal/vm/wsl/provision.go` |
| F-11 | `internal/vm/wsl/hostnet*.go`、`assets/apply-network.sh`、`engineapi.InjectEnv` |
| F-12 | `internal/core/registry.go`、`internal/vm/wsl/hostcli.go`(`Login`) |
| F-14 | `internal/core/diagnostics.go`、`internal/diag`、`internal/vm/wsl/diagnostics.go` |
| I-09 | `internal/engineapi/warnings.go`(作成の応答の警告)、engine-agent の通知(`notice:`)、アプリの Windows 通知 |

## 文言を足すとき

利用者に見える文言は、日本語と英語を並べて書く(F-47)。

- Go は `i18n.T("日本語", "English")`。パッケージの変数や、比べるためのエラーは、言語が決まる前に作られるので、`i18n.Lazy` と `i18n.Error` を使う。
- 画面は `frontend/src/i18n.ts` の `t("日本語", "English")`。HTML に直接書くものは、`lang="ja"` と `lang="en"` の要素を並べる。
- 片方しかない文言と、書式の引数が合わないものは、`internal/i18n/source_test.go` が見つける。

## 実機で試すとき

CI の成果物 `packages`(Windows)と `packages-macos`(macOS)に、リリースと同じ配布物が入っている。
Windows で専用の VM を作るときは、設定からセットアップを開く(F-10)。セットアップは次を順に行う。

1. WSL2 が使えるかの確認(`wsl --status`)
2. ホストのプロキシ(環境変数、なければ WinINET)と、信頼されたルート証明書の読み取り
3. 専用ディストリ `merry-desktop-engine` の作成(`%LOCALAPPDATA%\merry-desktop-engine` に置く)
4. VM の起動
5. `docker run --rm hello-world`

フェーズ0のスクリプトで作ったディストリを使うときは、環境変数 `MERRY_ENGINE_NAME` で指定する。

```powershell
$env:MERRY_ENGINE_NAME = "phase0-engine"
.\merry-desktop.exe
```

## 開発用 CLI(merry-dev)

`cmd/merry-dev` は、WSL の中(開発に使う Ubuntu など)から VM を操作する Linux 用のコマンド。
アプリと同じコアと WSL バックエンドを使い、`wsl.exe` を呼んで VM を動かす。
Windows 側には何も置かないので、署名のない exe を起動できない環境でも使える。

```bash
docker compose run --rm builder make dev   # bin/merry-dev を作る
./bin/merry-dev setup        # VM の作成から hello-world まで(初回は約20秒)
./bin/merry-dev start        # 起動して、Ctrl+C まで動かしたままにする
docker --context merry-dev-engine ps   # start の間、このディストリの docker CLI から使える
./bin/merry-dev status
./bin/merry-dev resources [-cpus N] [-memory MiB] [-disk GiB] [-restart]
./bin/merry-dev diagnostics [-o report.zip]
./bin/merry-dev stop
./bin/merry-dev ui            # 画面(merry ui と同じものと、VM の設定)を Windows のブラウザで開く
./bin/merry-dev unregister -yes   # VM を中身ごと消す
```

- 既定の VM 名は `merry-dev-engine`。アプリの VM(`merry-desktop-engine`)とは別になる。`-name` で変えられる。
- `start` の間は、WSL の既定のディストリと連携する(ルートのバインドマウントと、docker CLI があれば context の作成)。
  `-v $PWD:/src` や Compose の `./` のバインドマウントも、このディストリのパスのまま使える。
- `.wslconfig` と VM のディスクは、Windows のユーザーフォルダ(`%USERPROFILE%`、`%LOCALAPPDATA%`)に置く。
- `resources -restart` で CPU とメモリを反映すると、WSL 全体が再起動する(ほかのディストリも止まる)。

### 画面の確認(merry-dev ui)

`merry-dev ui` は、アプリと同じ画面(`frontend/`)を `127.0.0.1:18765` で配信し、Windows のブラウザで開く
(WSL が localhost を Windows に転送する)。画面の操作は、本物のコアと VM に届く。
プロジェクトの画面は `merry ui` と同じもので、`merry-dev ui` では専用 VM の設定も開ける。ふだん使うのは `merry ui`。

- 画面からの呼び出しは `frontend/src/native.ts` に集めてある。アプリでは Wails の呼び出し、
  `merry-dev ui` では HTTP(`internal/devui`)を使う。Go 側はどちらも `internal/appservice.Service`。
- 待ち受けはループバックだけ。API には URL のランダムなトークンと、ループバックの Host ヘッダーが要る
  (ほかのプロセスや、ブラウザで開いたほかのサイトからは操作できない)。
- トレイはない。代わりに設定画面の「起動」「停止」「再起動」と、上部のリンク(設定 / セットアップ)を使う。
- `-open=false` でブラウザを開かない。`-addr` で待ち受けを変えられる。

扱えないもの(Windows でしか動かないもの):

- トレイ(画面は `merry-dev ui` で確認できる)
- 名前付きパイプ(Windows の docker CLI からの接続)
- Windows の docker CLI、PATH、`docker login`(セットアップの「ターミナルの設定」は飛ばす)
- Windows の信頼されたルート証明書の取り込み(WSL の中からは読めない)

## 動作確認

作業用PCは Smart App Control で署名のない exe を起動できないため、動作確認は CI で行う。

## CI

`.github/workflows/build.yml` は、同じ Makefile を、ビルド用イメージと同じ版の Go と Node.js で直接動かす
(setup-go と setup-node のキャッシュを効かせるため)。

- `build` ジョブ: `make all`(lint、Linux でのテスト、Windows 向けのビルド)。`make package` も行い、成果物 `packages` を残す
- `windows-app` ジョブ: インストーラーで入れて起動し、画面が Go 側とつながること(ログの `window ready`)と、
  アンインストールでファイルが残らないことを確かめる。画面の写真を成果物に残す
- `macos` ジョブ: Apple Silicon の macOS でテストし、dmg を作り、そこから入れて起動する(同じ確認)
- `release` ジョブ: `main` だけ。`VERSION` が `-dev` などの付かない版で、そのリリースがまだなければ作る
- `windows` ジョブ: Windows で `go test ./internal/...`(名前付きパイプ、レジストリ、証明書ストアのテストを含む)。
  Windows 向けの `go vet` とビルドは `build` ジョブが行う。埋め込むフロントと engine-agent は仮のファイルで代える。
  Go のキャッシュは D: に置き、`actions/cache` で扱う(setup-go のキャッシュより復元がずっと速い)
- `builder-image.yml`: `build/dev/` か `compose.yaml` が変わったときだけ、ビルド用イメージを作って中で `make all` を動かす

Go と Node.js の版は `build/dev/Dockerfile` と `build.yml` の両方に書いてあるので、そろえて変える。
実機での確認は、別のPCで行う。

- `engine` ジョブ: 本物の Docker Engine で、`examples/shop` の状態の判定と、かたづけの判定・削除をテストする

## リリース

1. `VERSION` を出す版(例 `0.1.0`)にし、`docs/releases/<版>.md` にリリースノートを書いた PR をマージする。
2. `main` の CI がすべて通ると、`release` ジョブが、そこで試した配布物でタグとリリースを作る。
3. `VERSION` を次の版の `-dev` に上げる。
