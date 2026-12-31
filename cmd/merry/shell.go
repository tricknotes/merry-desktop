package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/tricknotes/merry-desktop/internal/host"
	"github.com/tricknotes/merry-desktop/internal/i18n"
	"github.com/tricknotes/merry-desktop/internal/inventory"
)

var shellUsage = i18n.Lazy(`使い方: merry shell [-project 名前] [-u ユーザー] [サービス] [-- コマンド]

動いているコンテナの中でシェル(bash、なければ sh)を開きます。
うしろに -- コマンド を付けると、シェルの代わりにそのコマンドを動かします。
動いているサービスが1つなら、サービスは省けます。終了コードは、中のものと同じです。

  merry shell api
  merry shell -u root api
  merry shell db -- pg_dump -U postgres app > app.sql

  -project 名前    プロジェクト(省くと、いまのフォルダのもの)
  -u ユーザー       コンテナの中のユーザー(省くと、イメージで決めたユーザー)
`, `usage: merry shell [-project NAME] [-u USER] [SERVICE] [-- COMMAND]

Opens a shell (bash, or sh without it) in a running container.
With -- COMMAND, runs that command instead of a shell.
SERVICE can be left out if only one is running. The exit code is that of the program inside.

  merry shell api
  merry shell -u root api
  merry shell db -- pg_dump -U postgres app > app.sql

  -project NAME    the project (default: the one of the current folder)
  -u USER          the user in the container (default: the one of the image)
`)

type shellRequest struct {
	project, user, service string
	command                []string
}

func shellArgs(args []string) (r shellRequest, err error) {
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		name, value, inline := strings.Cut(a, "=")
		switch {
		case a == "--":
			if len(args) == 0 {
				return r, errors.New(i18n.T("-- のうしろに、動かすコマンドを指定してください", "Give a command to run after --"))
			}
			r.command = args
			return r, nil
		case slices.Contains([]string{"-u", "--user", "-user", "-project", "--project"}, name):
			if !inline {
				if len(args) == 0 {
					return r, fmt.Errorf(i18n.T("%s の値を指定してください", "Give a value for %s"), name)
				}
				value, args = args[0], args[1:]
			}
			if strings.HasSuffix(name, "project") {
				r.project = value
			} else {
				r.user = value
			}
		case strings.HasPrefix(a, "-"):
			return r, fmt.Errorf(i18n.T("%s というオプションはありません\n\n%s", "There is no option %s\n\n%s"), a, shellUsage)
		case r.service != "":
			return r, fmt.Errorf(i18n.T("余分な引数があります: %s(コマンドは -- のうしろに書きます)", "Unexpected argument: %s (a command goes after --)"), a)
		default:
			r.service = a
		}
	}
	return r, nil
}

// inside picks the container to work in.
func inside(p inventory.Project, service string) (inventory.Container, error) {
	var running []string
	var found []inventory.Container
	for _, s := range p.Services {
		for _, c := range s.Containers {
			if c.State != "running" || (service != "" && s.Name != service) {
				continue
			}
			found = append(found, c)
			if !slices.Contains(running, s.Name) {
				running = append(running, s.Name)
			}
		}
	}
	known := slices.ContainsFunc(p.Services, func(s inventory.Service) bool { return s.Name == service })
	switch {
	case service != "" && !known:
		return inventory.Container{}, fmt.Errorf(i18n.T("%s に %s というサービスはありません(merry status %s で一覧を表示します)", "%s has no service %s (merry status %s lists them)"), p.Name, service, p.Name)
	case len(found) == 0 && service != "":
		return inventory.Container{}, fmt.Errorf(i18n.T("%s は動いていません", "%s is not running"), service)
	case len(found) == 0:
		return inventory.Container{}, fmt.Errorf(i18n.T("%s で動いているサービスはありません", "No service of %s is running"), p.Name)
	case len(running) > 1:
		return inventory.Container{}, fmt.Errorf(i18n.T("サービスを指定してください: %s", "Choose a service: %s"), strings.Join(running, ", "))
	}
	// The one docker compose exec would take, not one of docker compose run.
	i := slices.IndexFunc(found, func(c inventory.Container) bool { return !c.OneOff })
	return found[max(i, 0)], nil
}

// shell runs a shell or a command in a container (F-43).
func (a *app) shell(ctx context.Context, args []string) error {
	if isHelp(args) {
		fmt.Fprint(a.out, shellUsage)
		return nil
	}
	r, err := shellArgs(args)
	if err != nil {
		return err
	}
	p, err := a.project(ctx, r.project)
	if err != nil {
		return err
	}
	c, err := inside(p, r.service)
	if err != nil {
		return err
	}
	exe := []string{"exec", "-i"}
	if isTerminal(os.Stdin) && isTerminal(os.Stdout) {
		exe = append(exe, "-t")
		if kind := os.Getenv("TERM"); kind != "" {
			exe = append(exe, "-e", "TERM="+kind)
		}
	}
	if r.user != "" {
		exe = append(exe, "-u", r.user)
	}
	command := r.command
	if command == nil {
		command = inventory.ShellCommand
	}
	cmd, err := host.DockerCommand(context.WithoutCancel(ctx), a.board.Engine(ctx).Endpoint, append(append(exe, c.ID), command...)...)
	if err != nil {
		return fmt.Errorf(i18n.T("docker コマンドが見つかりません: %w", "The docker command was not found: %w"), err)
	}
	// Not bound to the context: Ctrl+C is for the program in the container.
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	start := time.Now()
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if r.command == nil && exit.ExitCode() == 127 && time.Since(start) < 2*time.Second {
			return inventory.ErrNoShell
		}
		return exitCode(max(exit.ExitCode(), 1))
	}
	return err
}

func isTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }
