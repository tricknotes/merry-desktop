package inventory

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tricknotes/merry-desktop/internal/dockerapi"
)

const allocated = "failed to set up container networking: driver failed programming external connectivity on endpoint b-web-1 (229f): Bind for 0.0.0.0:3000 failed: port is already allocated"

func TestParseConflict(t *testing.T) {
	for message, want := range map[string]Conflict{
		allocated: {Port: 3000, ip: "0.0.0.0"},
		"driver failed: failed to bind host port 0.0.0.0:13005/tcp: address already in use":                                                                                        {Port: 13005, Proto: "tcp", ip: "0.0.0.0", Outside: true},
		"failed to bind host port for [::]:8080:172.17.0.2:80/tcp: address already in use":                                                                                         {Port: 8080, Proto: "tcp", ip: "[::]", Outside: true},
		"Error starting userland proxy: listen tcp4 0.0.0.0:80: bind: address already in use":                                                                                      {Port: 80, Proto: "tcp", ip: "0.0.0.0", Outside: true},
		"Ports are not available: exposing port UDP 127.0.0.1:53 -> 127.0.0.1:0: address already in use":                                                                           {Port: 53, Proto: "udp", ip: "127.0.0.1", Outside: true},
		`Error response from daemon: Conflict. The container name "/redis" is already in use by container "846b". You have to remove (or rename) that container to be able to ...`: {Name: "redis"},
	} {
		got := parseConflict(message)
		if got == nil || *got != want {
			t.Errorf("%s\n  = %+v, want %+v", message, got, want)
		}
	}
	if got := parseConflict(`exec: "nope": executable file not found in $PATH`); got != nil {
		t.Errorf("another error = %+v", got)
	}
}

func TestConflictHolder(t *testing.T) {
	all := []Container{
		{ID: "u", Project: "dns", Service: "dns", Ports: []Port{{IP: "0.0.0.0", Public: 3000, Proto: "udp"}}},
		{ID: "l", Project: "local", Service: "web", Ports: []Port{{IP: "127.0.0.1", Public: 3000, Proto: "tcp"}}},
		{ID: "n", Name: "redis"},
	}
	for _, tc := range []struct {
		c    Conflict
		want string
	}{
		{Conflict{Port: 3000, Proto: "tcp", ip: "0.0.0.0"}, "ポート 3000 は local の web が使っているので、起動できません"},
		{Conflict{Port: 3000, Proto: "tcp", ip: "192.168.0.2", Outside: true}, "ポート 3000 を、このエンジンのコンテナではない"},
		{Conflict{Port: 3001, ip: "0.0.0.0"}, "今使っているコンテナはありません"},
		{Conflict{Port: 3000, Proto: "udp", ip: "[::]"}, "ポート 3000/udp は dns の dns"},
		{Conflict{Name: "redis"}, "コンテナ名 redis は コンテナ redis が使っているので、作れません"},
	} {
		tc.c.find(all, "self")
		if got := tc.c.Reason(); !strings.Contains(got, tc.want) {
			t.Errorf("%s, want %s", got, tc.want)
		}
	}
}

func TestBuildNamesWhoHasThePort(t *testing.T) {
	c := func(id, project, state string) dockerapi.Container {
		return dockerapi.Container{ID: id, Names: []string{"/" + id}, State: state, Created: time.Now().Unix(),
			Labels: map[string]string{labelProject: project, labelService: "web"}}
	}
	a, b := c("a", "portal", "running"), c("b", "portal-feature", "created")
	a.Ports = []dockerapi.Port{{IP: "0.0.0.0", PublicPort: 3000, PrivatePort: 80, Type: "tcp"}}
	var failed dockerapi.ContainerDetail
	failed.State.Status, failed.State.Error = "created", allocated
	snap := Build(Raw{Containers: []dockerapi.Container{a, b}, Details: map[string]dockerapi.ContainerDetail{"b": failed}}, nil, time.Now())
	p := snap.Projects[0] // failed ones come first
	s := p.Services[0]
	if s.Conflict == nil || s.Conflict.Holder == nil || s.Conflict.Holder.ID != "a" || s.Reason != "ポート 3000 は portal の web が使っているので、起動できません" {
		t.Errorf("service = %+v", s)
	}

	addAbsent(&p, []Declared{{Name: "redis", ContainerName: "a"}, {Name: "own", ContainerName: "b"}}, allContainers(snap))
	if s := service(t, p, "redis"); s.Conflict == nil || s.Conflict.Holder.Project != "portal" || s.Health != Stopped {
		t.Errorf("a taken name: %+v", s)
	}
	if s := service(t, p, "own"); s.Conflict != nil {
		t.Errorf("its own name: %+v", s.Conflict)
	}
}

func TestExplainKeepsOtherErrors(t *testing.T) {
	all := []Container{{ID: "a", Project: "portal", Service: "web", Ports: []Port{{IP: "0.0.0.0", Public: 3000, Proto: "tcp"}}}}
	got := explainWith(errors.New(" Container b-web-1 Starting\nb-web-1: "+allocated+"\n"+allocated+"\nb-db-1: no such file"), all).Error()
	if got != "ポート 3000 は portal の web が使っているので、起動できません\nb-db-1: no such file" {
		t.Errorf("explained = %s", got)
	}
}
