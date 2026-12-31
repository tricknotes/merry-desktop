package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"time"

	"github.com/tricknotes/merry-desktop/frontend"
	"github.com/tricknotes/merry-desktop/internal/appservice"
	"github.com/tricknotes/merry-desktop/internal/devui"
	"github.com/tricknotes/merry-desktop/internal/folders"
	"github.com/tricknotes/merry-desktop/internal/host"
	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// ui serves the main window to a browser on this machine (F-37).
func (a *app) ui(ctx context.Context, args []string) error {
	fset := flag.NewFlagSet("ui", flag.ContinueOnError)
	addr := fset.String("addr", "127.0.0.1:0", i18n.T("待ち受けるアドレス(ループバックだけ。ポート 0 は空いているものを使う)", "`address` to listen on (loopback only; port 0 takes a free one)"))
	open := fset.Bool("open", true, i18n.T("ブラウザを開く", "open the browser"))
	if err := fset.Parse(args); err != nil {
		return err
	}
	hostName, port, err := net.SplitHostPort(*addr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(hostName); ip == nil || !ip.IsLoopback() {
		return errors.New(i18n.T("-addr には 127.0.0.1 のようなループバックのアドレスを指定してください", "Give a loopback address such as 127.0.0.1 for -addr"))
	}
	service := appservice.New(nil, a.store, nil)
	service.Board = a.board
	service.Envs = a.envs
	service.History = host.NewHistory(a.board)
	defer service.CloseShells()
	dist, err := fs.Sub(frontend.Dist, "dist")
	if err != nil {
		return err
	}
	srv, err := devui.New(service, dist)
	if err != nil {
		return err
	}
	service.Emit = srv.Emit
	l, err := net.Listen("tcp", net.JoinHostPort(hostName, port))
	if err != nil {
		return err
	}
	httpSrv := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = httpSrv.Serve(l) }()
	defer httpSrv.Close()
	go a.board.Watch(ctx, func() { srv.Emit(appservice.EventBoard, nil) })

	url := fmt.Sprintf("http://%s/?token=%s", l.Addr(), srv.Token)
	fmt.Println(url)
	fmt.Println(i18n.T("この URL を知っている人は、この PC の Docker を操作できます。Ctrl+C で終わります。", "Anyone who knows this URL can control Docker on this computer. Press Ctrl+C to stop."))
	if *open {
		if err := openBrowser(url); err != nil {
			fmt.Println(i18n.T("ブラウザを開けませんでした。上の URL を開いてください。", "Could not open the browser. Open the URL above."))
		}
	}
	<-ctx.Done()
	return nil
}

func openBrowser(url string) error {
	switch {
	case runtime.GOOS == "darwin":
		return exec.Command("open", url).Run()
	case runtime.GOOS == "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Run()
	case folders.InWSL():
		// WSL forwards localhost, so the browser of Windows can open it.
		return exec.Command("powershell.exe", "-NoProfile", "-Command", "Start-Process", "'"+url+"'").Run()
	}
	return exec.Command("xdg-open", url).Run()
}
