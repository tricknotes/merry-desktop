package inventory

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tricknotes/merry-desktop/internal/dockerapi"
	"github.com/tricknotes/merry-desktop/internal/folders"
	"github.com/tricknotes/merry-desktop/internal/i18n"
)

const (
	labelProject     = "com.docker.compose.project"
	labelService     = "com.docker.compose.service"
	labelDir         = "com.docker.compose.project.working_dir"
	labelConfigHash  = "com.docker.compose.config-hash"
	labelConfigFiles = "com.docker.compose.project.config_files"
	labelDependsOn   = "com.docker.compose.depends_on"
	labelOneOff      = "com.docker.compose.oneoff"
	labelVolume      = "com.docker.compose.volume"
	labelNetwork     = "com.docker.compose.network"
	labelAnonymous   = "com.docker.volume.anonymous"
)

// staleAfter: a failure in a project that has been down this long is history,
// not something to look at.
const staleAfter = 24 * time.Hour

// Raw is what the engine reported.
type Raw struct {
	Containers []dockerapi.Container
	// Details by container ID; a container removed meanwhile has none.
	Details map[string]dockerapi.ContainerDetail

	listening map[string]verdict // by container ID, of those without a healthcheck
	Volumes   []dockerapi.Volume
	Networks  []dockerapi.Network
	Images    []dockerapi.Image
}

// Build assembles the snapshot. known are the folders remembered for projects
// whose containers are gone.
func Build(raw Raw, known map[string]Known, now time.Time) Snapshot {
	projects := map[string]*Project{}
	project := func(name string) *Project {
		p := projects[name]
		if p == nil {
			p = &Project{
				Name: name, Services: []Service{}, Volumes: []string{}, Networks: []string{}, ConfigFiles: []string{},
				Needs: []Need{}, NeededBy: []string{},
				Folder: folders.Info{State: folders.Unknown},
			}
			if k, ok := known[name]; ok {
				p.Dir, p.LastUsed = k.Dir, k.LastUsed
				p.ConfigFiles = append(p.ConfigFiles, k.ConfigFiles...)
			}
			projects[name] = p
		}
		return p
	}

	snap := Snapshot{Projects: []Project{}, Loose: []Container{}, Volumes: []Volume{}, Networks: []Network{}, Bridges: []Bridge{}, Images: []Image{}}
	volumeUsers, networkUsers, imageUsers := map[string][]string{}, map[string][]string{}, map[string][]string{}
	networkProjects := map[string][]string{}
	services := map[string]map[string][]Container{}
	depends := map[string]map[string][]Dependency{}
	hostNetwork := map[string]bool{}
	projectOf := map[string]string{} // of a container
	bridges := map[string]bool{}     // names of containers
	owner := map[string]string{}     // the project of a network
	for _, n := range raw.Networks {
		owner[n.Name] = n.Labels[labelProject]
	}

	for _, rc := range raw.Containers {
		detail, inspected := raw.Details[rc.ID]
		c := container(rc, detail, inspected)
		if v, ok := raw.listening[rc.ID]; ok && c.Health == OK {
			c.Health, c.Reason, c.Unchecked, c.closed = v.health, v.reason, v.unchecked, v.closed
		}
		projectOf[c.Name] = c.Project
		if b, ok := bridge(c, owner); ok {
			snap.Bridges = append(snap.Bridges, b)
			bridges[c.Name] = true
		}
		imageUsers[rc.ImageID] = append(imageUsers[rc.ImageID], c.Name)
		for _, m := range c.Mounts {
			if m.Type == "volume" && !slices.Contains(volumeUsers[m.Name], c.Name) {
				volumeUsers[m.Name] = append(volumeUsers[m.Name], c.Name)
			}
		}
		for _, n := range c.Networks {
			networkUsers[n] = append(networkUsers[n], c.Name)
			if c.Project != "" && !slices.Contains(networkProjects[n], c.Project) {
				networkProjects[n] = append(networkProjects[n], c.Project)
			}
		}
		if c.Project == "" {
			snap.Loose = append(snap.Loose, c)
			continue
		}
		p := project(c.Project)
		if dir := rc.Labels[labelDir]; dir != "" && !c.OneOff {
			p.Dir = dir
			p.ConfigFiles = splitList(rc.Labels[labelConfigFiles])
		}
		used := c.Finished
		if c.Active() {
			used = now
		} else if used.IsZero() {
			used = c.Created
		}
		if used.After(p.LastUsed) {
			p.LastUsed = used
		}
		if services[c.Project] == nil {
			services[c.Project] = map[string][]Container{}
			depends[c.Project] = map[string][]Dependency{}
		}
		services[c.Project][c.Service] = append(services[c.Project][c.Service], c)
		if !c.OneOff {
			depends[c.Project][c.Service] = parseDependsOn(rc.Labels[labelDependsOn])
		}
		if detail.HostConfig.NetworkMode == "host" {
			hostNetwork[c.Project+"/"+c.Service] = true
		}
	}

	explainConflicts(services, snap.Loose)

	for _, v := range raw.Volumes {
		vol := Volume{
			Name: v.Name, Short: v.Labels[labelVolume], Project: v.Labels[labelProject], Driver: v.Driver,
			Created: parseTime(v.CreatedAt), UsedBy: nonNil(volumeUsers[v.Name]),
		}
		_, labeled := v.Labels[labelAnonymous]
		vol.Anonymous = labeled || (vol.Project == "" && anonymousName.MatchString(v.Name))
		if vol.Short == "" {
			vol.Short = v.Name
		}
		if vol.Project != "" {
			p := project(vol.Project)
			p.Volumes = append(p.Volumes, vol.Name)
		}
		snap.Volumes = append(snap.Volumes, vol)
	}
	for _, n := range raw.Networks {
		net := Network{
			ID: n.ID, Name: n.Name, Short: n.Labels[labelNetwork], Project: n.Labels[labelProject], Driver: n.Driver,
			BuiltIn: n.Name == "bridge" || n.Name == "host" || n.Name == "none", Created: n.Created,
			UsedBy: nonNil(networkUsers[n.Name]), Projects: nonNil(networkProjects[n.Name]),
		}
		if net.Short == "" {
			net.Short = n.Name
		}
		// The list shows only the first few. What connects this project with
		// others comes first, then the containers of others.
		order := func(name string) int {
			switch {
			case bridges[name]:
				return 0
			case projectOf[name] != net.Project:
				return 1
			}
			return 2
		}
		sort.SliceStable(net.UsedBy, func(i, j int) bool { return order(net.UsedBy[i]) < order(net.UsedBy[j]) })
		if net.Project != "" {
			p := project(net.Project)
			p.Networks = append(p.Networks, net.Name)
		}
		snap.Networks = append(snap.Networks, net)
	}
	for _, i := range raw.Images {
		img := Image{
			ID: i.ID, Tags: []string{}, Project: i.Labels[labelProject], Size: i.Size,
			Created: time.Unix(i.Created, 0), UsedBy: nonNil(imageUsers[i.ID]),
		}
		for _, t := range i.RepoTags {
			if t != "<none>:<none>" {
				img.Tags = append(img.Tags, t)
			}
		}
		snap.Images = append(snap.Images, img)
	}

	for name, p := range projects {
		p.Services = buildServices(services[name], depends[name], func(service string) bool {
			return hostNetwork[name+"/"+service]
		})
		finishProject(p, now)
		snap.Projects = append(snap.Projects, *p)
	}
	sortProjects(snap.Projects)
	sort.Slice(snap.Loose, func(i, j int) bool { return snap.Loose[i].Name < snap.Loose[j].Name })
	sort.Slice(snap.Bridges, func(i, j int) bool { return snap.Bridges[i].Container < snap.Bridges[j].Container })
	sort.Slice(snap.Volumes, func(i, j int) bool { return snap.Volumes[i].Name < snap.Volumes[j].Name })
	sort.Slice(snap.Networks, func(i, j int) bool { return snap.Networks[i].Name < snap.Networks[j].Name })
	sort.SliceStable(snap.Images, func(i, j int) bool { return snap.Images[i].Size > snap.Images[j].Size })
	return snap
}

// bridge reports whether a container joins the networks that several other
// projects made. One that joins those of a single project is a plain user of it.
func bridge(c Container, owner map[string]string) (Bridge, bool) {
	b := Bridge{ID: c.ID, Container: c.Name, Project: c.Project, Health: c.Health, Status: c.Status}
	if b.Health == Done { // it is no job: nobody waits for its end
		b.Health = Stopped
	}
	for _, n := range c.Networks {
		if p := owner[n]; p != "" && p != c.Project && !slices.Contains(b.Projects, p) {
			b.Projects = append(b.Projects, p)
		}
	}
	sort.Strings(b.Projects)
	return b, len(b.Projects) > 1 && !c.OneOff
}

func sortProjects(ps []Project) {
	sort.Slice(ps, func(i, j int) bool {
		if x, y := rank(ps[i].Health), rank(ps[j].Health); x != y {
			return x < y
		}
		return ps[i].Name < ps[j].Name
	})
}

// explainConflicts replaces the words of the engine about a port or a name in
// use by who has it.
func explainConflicts(services map[string]map[string][]Container, loose []Container) {
	all := slices.Clone(loose)
	for _, p := range services {
		for _, cs := range p {
			all = append(all, cs...)
		}
	}
	explain := func(cs []Container) {
		for i := range cs {
			if c := cs[i].conflict; c != nil {
				c.find(all, cs[i].ID)
				cs[i].Reason = c.Reason()
			}
		}
	}
	explain(loose)
	for _, p := range services {
		for _, cs := range p {
			explain(cs)
		}
	}
}

// rank orders what needs attention first.
func rank(h Health) int {
	return slices.Index([]Health{Failed, Warning, Starting, OK, Done, Stopped}, h)
}

var anonymousName = regexp.MustCompile(`^[0-9a-f]{64}$`)

func container(rc dockerapi.Container, d dockerapi.ContainerDetail, inspected bool) Container {
	c := Container{
		ID: rc.ID, Name: rc.Name(), Project: rc.Labels[labelProject], Service: rc.Labels[labelService],
		Image: rc.Image, ImageID: rc.ImageID, State: rc.State, Status: rc.Status,
		OneOff: strings.EqualFold(rc.Labels[labelOneOff], "true"), Created: time.Unix(rc.Created, 0),
		Restarts: d.RestartCount, Ports: ports(rc.Ports), Mounts: []Mount{}, Networks: []string{}, Tty: d.Config.Tty, env: d.Config.Env,
	}
	for _, m := range rc.Mounts {
		c.Mounts = append(c.Mounts, Mount{Type: m.Type, Name: m.Name, Source: m.Source, Target: m.Destination, ReadOnly: !m.RW})
	}
	sort.Slice(c.Mounts, func(i, j int) bool { return c.Mounts[i].Target < c.Mounts[j].Target })
	for n := range rc.NetworkSettings.Networks {
		c.Networks = append(c.Networks, n)
	}
	sort.Strings(c.Networks)
	if inspected && !c.Active() && d.State.FinishedAt.Year() > 2000 {
		c.Finished = d.State.FinishedAt
	}
	c.ExitCode = d.State.ExitCode
	if !inspected {
		c.ExitCode = exitCode(rc.Status)
	}
	c.Health, c.Reason = judge(rc, d, c.ExitCode)
	if c.Health == Failed && !c.Active() {
		c.conflict = parseConflict(d.State.Error)
	}
	if h := d.State.Health; h != nil && c.Health != OK && c.Active() {
		for i := len(h.Log) - 1; i >= 0; i-- {
			if h.Log[i].ExitCode != 0 {
				c.Output = clip(strings.TrimSpace(h.Log[i].Output), 2000)
				break
			}
		}
	}
	return c
}

// judge decides the state of one container and explains it.
func judge(rc dockerapi.Container, d dockerapi.ContainerDetail, exit int) (Health, string) {
	switch rc.State {
	case "running":
		switch {
		case strings.Contains(rc.Status, "(unhealthy)"):
			return Failed, i18n.T("healthcheck が失敗しています", "the healthcheck is failing")
		case strings.Contains(rc.Status, "(health: starting)"):
			return Starting, i18n.T("healthcheck の成功を待っています", "waiting for the healthcheck to succeed")
		}
		return OK, ""
	case "restarting":
		if d.State.OOMKilled {
			return Failed, i18n.T("メモリ不足で落ち、再起動を繰り返しています", "it keeps running out of memory and restarting")
		}
		return Failed, fmt.Sprintf(i18n.T("終了コード %d で落ち、再起動を繰り返しています", "it keeps failing with exit code %d and restarting"), exit)
	case "paused":
		return Warning, i18n.T("一時停止しています", "paused")
	case "created":
		if d.State.Error != "" {
			return Failed, i18n.T("起動できませんでした: ", "could not start: ") + d.State.Error
		}
		return Stopped, i18n.T("まだ起動していません", "not started yet")
	case "removing":
		return Stopped, i18n.T("削除しています", "being removed")
	}
	switch {
	case d.State.OOMKilled:
		return Failed, i18n.T("メモリ不足で強制終了しました", "killed because it ran out of memory")
	case d.State.Error != "":
		return Failed, i18n.T("起動できませんでした: ", "could not start: ") + d.State.Error
	case exit == 0:
		return Done, i18n.T("正常に終了しました", "finished successfully")
	case exit == 137:
		return Stopped, i18n.T("強制終了されました(終了コード 137)", "killed (exit code 137)")
	case exit == 130 || exit == 143:
		// SIGINT or SIGTERM: somebody stopped it.
		return Stopped, i18n.T("停止しました", "stopped")
	}
	return Failed, fmt.Sprintf(i18n.T("終了コード %d で終了しました%s", "exited with code %d%s"), exit, exitHint(exit))
}

func exitHint(code int) string {
	switch code {
	case 126:
		return i18n.T("(コマンドを実行する権限がありません)", " (no permission to run the command)")
	case 127:
		return i18n.T("(コマンドが見つかりません)", " (command not found)")
	case 139:
		return i18n.T("(メモリの不正なアクセス)", " (invalid memory access)")
	}
	return ""
}

var exitedStatus = regexp.MustCompile(`^(?:Exited|Restarting) \((\d+)\)`)

func exitCode(status string) int {
	if m := exitedStatus.FindStringSubmatch(status); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

func buildServices(byName map[string][]Container, depends map[string][]Dependency, hostNetwork func(string) bool) []Service {
	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	sort.Strings(names)

	// A job is a service others wait on to complete.
	jobs := map[string]bool{}
	for _, deps := range depends {
		for _, d := range deps {
			if d.Condition == "service_completed_successfully" {
				jobs[d.Service] = true
			}
		}
	}

	out := make([]Service, 0, len(names))
	index := map[string]int{}
	for _, n := range names {
		s := Service{
			Name: n, Containers: byName[n], DependsOn: []Dependency{}, Ports: []Port{}, Volumes: []Mount{},
			Networks: []string{}, Affects: []string{}, BlockedBy: []string{}, HostNetwork: hostNetwork(n), ClosedPorts: []int{},
		}
		sort.Slice(s.Containers, func(i, j int) bool { return s.Containers[i].Name < s.Containers[j].Name })
		for _, d := range depends[n] {
			d.Missing = len(byName[d.Service]) == 0
			s.DependsOn = append(s.DependsOn, d)
		}
		s.Health, s.Reason = serviceHealth(s.Containers)
		for _, c := range s.Containers {
			if s.Conflict == nil && !c.OneOff && s.Health == Failed {
				s.Conflict = c.conflict
			}
		}
		for _, c := range s.Containers {
			if !c.OneOff && s.Health == OK && c.Unchecked {
				s.Unchecked = true
			}
			if s.Health == Warning && len(c.closed) > 0 {
				s.ClosedPorts = c.closed
			}
		}
		if jobs[n] && s.Health == OK {
			s.Health, s.Reason = Starting, i18n.T("完了を待っています", "waiting for it to finish")
		}
		for _, c := range s.Containers {
			if c.OneOff && len(s.Containers) > 1 {
				continue
			}
			s.Image = c.Image
			for _, p := range c.Ports {
				if !slices.Contains(s.Ports, p) {
					s.Ports = append(s.Ports, p)
				}
			}
			for _, m := range c.Mounts {
				if !slices.Contains(s.Volumes, m) {
					s.Volumes = append(s.Volumes, m)
				}
			}
			for _, net := range c.Networks {
				if !slices.Contains(s.Networks, net) {
					s.Networks = append(s.Networks, net)
				}
			}
		}
		index[n] = len(out)
		out = append(out, s)
	}

	// Who is affected by whom.
	dependents := map[string][]string{}
	for _, s := range out {
		for _, d := range s.DependsOn {
			dependents[d.Service] = append(dependents[d.Service], s.Name)
		}
	}
	for i := range out {
		seen := map[string]bool{out[i].Name: true}
		queue := append([]string{}, dependents[out[i].Name]...)
		for len(queue) > 0 {
			n := queue[0]
			queue = queue[1:]
			if seen[n] {
				continue
			}
			seen[n] = true
			out[i].Affects = append(out[i].Affects, n)
			queue = append(queue, dependents[n]...)
			if out[i].Health == Failed {
				j := index[n]
				out[j].BlockedBy = append(out[j].BlockedBy, out[i].Name)
			}
		}
		sort.Strings(out[i].Affects)
	}
	return out
}

// serviceHealth sums up the replicas. Containers from `docker compose run`
// only count when there is nothing else.
func serviceHealth(cs []Container) (Health, string) {
	var regular []Container
	for _, c := range cs {
		if !c.OneOff {
			regular = append(regular, c)
		}
	}
	if len(regular) == 0 {
		return Stopped, i18n.T("docker compose run で作られたコンテナだけがあります", "there are only containers made by docker compose run")
	}
	worst, active := regular[0], 0
	for _, c := range regular {
		if c.Active() {
			active++
		}
		if rank(c.Health) < rank(worst.Health) {
			worst = c
		}
	}
	if worst.Health == OK && active < len(regular) {
		return Warning, fmt.Sprintf(i18n.T("%d 個のうち %d 個だけが動いています", "only %[2]d of %[1]d are running"), len(regular), active)
	}
	return worst.Health, worst.Reason
}

func finishProject(p *Project, now time.Time) {
	p.Health = Stopped
	active := p.Active()
	for i := range p.Services {
		s := &p.Services[i]
		if !active && s.Health == Failed && now.Sub(p.LastUsed) > staleAfter {
			s.Health = Stopped
		}
		// Nothing runs: a service that ended with 0 was stopped, not completed.
		if !active && s.Health == Done {
			s.Health = Stopped
		}
	}
	// A blocked note about a failure that is history makes no sense.
	for i := range p.Services {
		p.Services[i].BlockedBy = slices.DeleteFunc(p.Services[i].BlockedBy, func(n string) bool {
			return !slices.ContainsFunc(p.Services, func(s Service) bool { return s.Name == n && s.Health == Failed })
		})
	}
	stopped := 0
	for _, s := range p.Services {
		switch s.Health {
		case Stopped:
			stopped++
		case Done:
		default:
			if p.Health == Stopped || rank(s.Health) < rank(p.Health) {
				p.Health = s.Health
			}
		}
	}
	if p.Health == OK && stopped > 0 {
		p.Health = Warning // some services were stopped while others run
	}
}

// parseDependsOn reads "db:service_healthy:false,redis:service_started:false".
// Old versions of Compose wrote only the names.
func parseDependsOn(label string) []Dependency {
	out := []Dependency{}
	for _, part := range splitList(label) {
		f := strings.Split(part, ":")
		d := Dependency{Service: f[0], Condition: "service_started"}
		if len(f) > 1 && f[1] != "" {
			d.Condition = f[1]
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Service < out[j].Service })
	return out
}

// ports drops the duplicate the engine lists for IPv6.
func ports(in []dockerapi.Port) []Port {
	out := []Port{}
	for _, p := range in {
		ip := p.IP
		if ip == "::" {
			ip = "0.0.0.0"
		}
		if v := (Port{IP: ip, Public: p.PublicPort, Private: p.PrivatePort, Proto: p.Type}); !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Private != out[j].Private {
			return out[i].Private < out[j].Private
		}
		return out[i].Public < out[j].Public
	})
	return out
}

func splitList(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	sort.Strings(s)
	return s
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
