# Merry Desktop

Docker と Docker Compose の状態を図で見せ、不要なコンテナやボリュームを数クリックで消せるデスクトップアプリです。
すでに使っている Docker Engine につながります。Compose ファイルや `docker` コマンドの使い方は変わりません。

![サービスの依存関係と、異常の原因を示す図](docs/images/graph.png)

- **図で分かる**: サービスを `depends_on` の順に並べ、何が壊れていて、どこに影響しているかを見せます。まだ起動していないサービスも出ます。
- **迷わず消せる**: フォルダがなくなった(git worktree を消した)プロジェクトの残りだけを、はじめから選んであります。消してよいか分からないものは選びません。
- **開発の手間を減らす**: 1 つのサービスだけの作り直し、コンテナのシェル、データベースのデータの保存と巻き戻し、負荷の推移、ビルドの失敗した行の表示ができます。
- **リポジトリをまたいで見える**: 「portal は idp を使う」とつなぐと、1 枚の図になり、順番に起動できます。
- **ターミナルからも使える**: `merry` コマンドで、同じ画面と同じ判定を使えます。
- **日本語と英語**: PC の言語に合わせます。画面の左下か `merry lang` で選べます。

## インストール

[Releases](https://github.com/tricknotes/merry-desktop/releases) から取ります。

| 環境 | ファイル |
| --- | --- |
| Windows 11(WSL2 の Engine、Docker Desktop など) | `merry-desktop-<版>-windows-x64-setup.exe` |
| macOS 12 以降、Apple Silicon(Colima、Docker Desktop など) | `merry-desktop-<版>-macos-arm64.dmg` |
| Linux、WSL の中(`merry` コマンド。画面はブラウザで開く) | `merry-<版>-linux-amd64.tar.gz`、`merry-<版>-linux-arm64.tar.gz` |

アプリには署名をしていないので、はじめて開くときに警告が出ます。

- **Windows**: 「Windows によって PC が保護されました」と出たら、「詳細情報」から「実行」を選びます([SmartScreen の説明](https://learn.microsoft.com/en-us/windows/apps/package-and-deploy/smartscreen-reputation))。
  スマート アプリ コントロールが有効な PC では、評価のない未署名のアプリはブロックされます(同じページ)。その場合は、WSL の中で `merry ui` を使ってください。
- **macOS**: 一度開こうとしたあと、「システム設定」の「プライバシーとセキュリティ」で「このまま開く」を選びます([Apple の説明](https://support.apple.com/en-us/102445))。

## merry コマンド

```bash
tar xzf merry-*-linux-amd64.tar.gz merry && sudo install merry /usr/local/bin/

merry ui                          # 画面をブラウザで開く
merry up                          # 環境変数を確かめて docker compose up する
merry rebuild api                 # api だけをビルドし直し、コンテナを入れ替える
merry wait                        # 準備が終わるまで待つ(失敗したら、理由を出して終了コード 1)
merry why                         # 動かないサービスの理由、ログ、足りない環境変数
merry builds -failed              # 最後に失敗したビルドの行と出力
merry shell api                   # api のコンテナでシェルを開く
merry snapshot save 移行前         # ボリュームのデータを保存する
merry snapshot restore 移行前      # 保存した時点に戻す
merry link portal idp             # portal は idp を使う、と覚える(merry up で先に起動する)
merry status                      # プロジェクトの状態
merry clean                       # 不要なものを表示する(消さない)
merry clean -gone -yes            # フォルダがなくなったプロジェクトのものだけを消す
merry clean -project shop -stop   # 使い終わったプロジェクトのもの(-yes で停止して削除)
merry lang en                     # 英語で表示する(ja、auto も選べる)
```

`status`、`wait`、`why`、`builds`、`snapshot`、`env`、`link`、`clean` は、`-json` をつけると JSON を出力します。Windows と macOS のアプリにも同じコマンドが入っています。

### 環境変数と秘匿値

`merry up` は、Compose ファイルが使う環境変数のうち値のないものを見つけ、取り出し方を最初の1回だけ聞いてから `docker compose up -d` します。値を出すコマンドなら何でも使えます。保存するのはコマンドだけで、値は保存しません。

```bash
merry up                                        # このフォルダのプロジェクトを起動する
merry env                                       # 変数の一覧(値は出さない)
merry env set DB_PASSWORD 'pass show shop/db'   # 変数ごとに決める
merry env with 'op run --env-file=.env.tpl --'  # まとめて渡すコマンドを決める
merry env run -- docker compose run --rm app bash
```

- 同じことを、画面の「環境変数」でもできます。
- 渡した値は、これまでどおりコンテナの環境変数になります。Docker を操作できる人は `docker inspect` で見られます。

## 開発

```bash
make merry && ./bin/merry ui                        # Go と Node.js が要ります
docker compose -f examples/shop/compose.yml up -d   # 13 サービスの見本(わざと 2 つ壊してあります)
```

- 仕様: [REQUIREMENTS.md](REQUIREMENTS.md)
- 開発環境とリリースの手順: [docs/development.md](docs/development.md)

ライセンスは [MIT](LICENSE) です。
