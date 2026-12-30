# Merry Desktop

Docker と Docker Compose の状態を図で見せ、不要なコンテナやボリュームを数クリックで消せるデスクトップアプリです。
すでに使っている Docker Engine につながります。Compose ファイルや `docker` コマンドの使い方は変わりません。

![サービスの依存関係と、異常の原因を示す図](docs/images/graph.png)

- **図で分かる**: サービスを `depends_on` の順に並べ、何が壊れていて、どこに影響しているかを見せます。まだ起動していないサービスも出ます。
- **迷わず消せる**: フォルダがなくなった(git worktree を消した)プロジェクトの残りだけを、はじめから選んであります。消してよいか分からないものは選びません。
- **ターミナルからも使える**: `merry` コマンドで、同じ画面と同じ判定を使えます。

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
merry status                      # プロジェクトの状態
merry clean                       # 不要なものを表示する(消さない)
merry clean -gone -yes            # フォルダがなくなったプロジェクトのものだけを消す
merry clean -project shop -stop   # 使い終わったプロジェクトのもの(-yes で停止して削除)
```

`status` と `clean` は、`-json` をつけると JSON を出力します。Windows と macOS のアプリにも同じコマンドが入っています。

## 開発

```bash
make merry && ./bin/merry ui                        # Go と Node.js が要ります
docker compose -f examples/shop/compose.yml up -d   # 13 サービスの見本(わざと 2 つ壊してあります)
```

- 仕様: [REQUIREMENTS.md](REQUIREMENTS.md)
- 開発環境とリリースの手順: [docs/development.md](docs/development.md)

ライセンスは [MIT](LICENSE) です。
