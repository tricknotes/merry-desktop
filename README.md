# merry-desktop

Docker と Docker Compose の状態を図で見せ、不要なコンテナやボリュームを数クリックで消せるデスクトップアプリ(開発中)。
Windows(WSL)と macOS で、すでに使っている Docker Engine につながります。

## 試す

```bash
make merry            # Go と Node.js が要ります
./bin/merry ui        # 画面をブラウザで開く
./bin/merry status    # プロジェクトの状態を表示する
./bin/merry clean     # 不要なものを表示する(-yes をつけると削除)
docker compose -f examples/shop/compose.yml up -d   # 13 サービスの見本
```

- 仕様: [REQUIREMENTS.md](REQUIREMENTS.md)
- 開発環境: [docs/development.md](docs/development.md)
