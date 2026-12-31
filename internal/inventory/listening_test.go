package inventory

import (
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestParsePorts(t *testing.T) {
	const out = "  sl  local_address rem_address   st tx_queue\r\n" +
		"   0: 00000000:138D 00000000:0000 0A 0\r\n" + // 5005
		"   1: 0B00007F:0FA0 00000000:0000 0A 0\r\n" + // 127.0.0.11
		"   2: 0100007F:1F90 00000000:0000 0A 0\r\n" + // loopback
		"   3: 0200A8C0:0050 0300A8C0:C350 01 0\r\n" + // a connection
		"   4: 00000000:9C40 00000000:0000 0A 0\r\n" + // ephemeral
		"  sl  local_address\r\n" +
		"   0: 00000000000000000000000000000000:0BB8 0:0 0A 0\r\n" + // 3000
		"   1: 00000000000000000000000001000000:0BB9 0:0 0A 0\r\n" + // ::1
		"   2: 0000000000000000FFFF00000100007F:0BBA 0:0 0A 0\r\n" + // ::ffff:127.0.0.1
		"   3: 00000000000000000000000000000000:138D 0:0 0A 0\r\n"
	if got := parsePorts(out); !slices.Equal(got, []int{3000, 5005}) {
		t.Errorf("ports = %v", got)
	}
}

func TestUsualPorts(t *testing.T) {
	var u Usual
	start := now
	at := func(d time.Duration, run, config string, open []int, want Health, unchecked bool) {
		t.Helper()
		if v := u.observe(open, run, config, start, now.Add(d)); v.health != want || v.unchecked != unchecked || (len(v.closed) > 0) != (want == Warning) {
			t.Errorf("after %v: %+v", d, v)
		}
	}
	at(0, "a", "c1", nil, OK, true) // still builds, or never listens
	at(10*time.Second, "a", "c1", []int{5005, 9000}, OK, false)
	at(20*time.Second, "a", "c1", nil, OK, true) // it was not open for long
	at(30*time.Second, "a", "c1", []int{5005}, OK, false)
	at(2*time.Minute, "a", "c1", []int{5005}, OK, false)
	if !slices.Equal(u.Ports, []int{5005}) {
		t.Fatalf("usual = %v", u.Ports)
	}
	at(10*time.Minute, "a", "c1", nil, Starting, false) // it builds again
	at(11*time.Minute, "a", "c1", nil, Starting, false)
	at(12*time.Minute, "a", "c1", nil, Warning, false)
	at(13*time.Minute, "a", "c1", []int{5005}, OK, false)

	start = now.Add(20 * time.Minute) // the next container
	at(21*time.Minute, "b", "c1", nil, Starting, false)
	at(26*time.Minute, "b", "c1", nil, Warning, false)
	at(27*time.Minute, "b", "c1", []int{6000}, OK, false) // it moved
	at(29*time.Minute, "b", "c1", []int{6000}, OK, false)
	if !slices.Equal(u.Ports, []int{6000}) {
		t.Errorf("usual = %v", u.Ports)
	}
	at(40*time.Minute, "b", "c2", nil, OK, true) // other settings: nothing is known
}

func TestPortStoreIsShared(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "ports.json")
	if err := (&PortStore{Path: path}).update("e", func(k map[string]Usual) { k["shop-web-1"] = Usual{Ports: []int{80}} }); err != nil {
		t.Fatal(err)
	}
	if got := (&PortStore{Path: path}).load()["e"]["shop-web-1"].Ports; !slices.Equal(got, []int{80}) {
		t.Errorf("ports = %v", got)
	}
}

func TestVerdictsShowInTheProject(t *testing.T) {
	var f fake
	f.container("shop", "web", "running", "Up 1 day", "")
	f.container("shop", "worker", "running", "Up 1 day", "")
	f.container("shop", "db", "running", "Up 1 day (unhealthy)", "")
	f.raw.listening = map[string]verdict{
		"shop-web-id":    {health: Warning, reason: "閉じています", closed: []int{80}},
		"shop-worker-id": {health: OK, unchecked: true},
		"shop-db-id":     {health: OK}, // the healthcheck knows better
	}
	p := Build(f.raw, map[string]Known{}, now).Projects[0]
	for _, s := range p.Services {
		want := map[string]Service{"web": {Health: Warning, ClosedPorts: []int{80}}, "worker": {Health: OK, Unchecked: true}, "db": {Health: Failed}}[s.Name]
		if s.Health != want.Health || s.Unchecked != want.Unchecked || !slices.Equal(s.ClosedPorts, want.ClosedPorts) {
			t.Errorf("%s = %+v", s.Name, s)
		}
	}
	for _, c := range Checks(p) {
		if want := map[string]Progress{"web": Trouble, "worker": Ready, "db": Trouble}[c.Service]; c.Progress != want || c.Unchecked != (c.Service == "worker") {
			t.Errorf("check = %+v", c)
		}
	}
}
