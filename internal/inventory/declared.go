package inventory

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"

	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// Declared is a service as the Compose files describe it.
type Declared struct {
	Name  string
	Image string
	// ContainerName is the fixed name, "" if docker compose makes one.
	ContainerName string
	DependsOn     []Dependency
}

// ParseConfig reads the output of `docker compose config --format json`. The
// rest of it (environment variables, for example) is not kept.
func ParseConfig(data []byte) ([]Declared, error) {
	_, declared, err := ParseProject(data)
	return declared, err
}

// ParseProject also returns the name of the project.
func ParseProject(data []byte) (string, []Declared, error) {
	var config struct {
		Name     string `json:"name"`
		Services map[string]struct {
			Image         string `json:"image"`
			ContainerName string `json:"container_name"`
			DependsOn     map[string]struct {
				Condition string `json:"condition"`
			} `json:"depends_on"`
		} `json:"services"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return "", nil, fmt.Errorf("read the Compose configuration: %w", err)
	}
	out := []Declared{}
	for name, s := range config.Services {
		d := Declared{Name: name, Image: s.Image, ContainerName: s.ContainerName, DependsOn: []Dependency{}}
		for on, how := range s.DependsOn {
			d.DependsOn = append(d.DependsOn, Dependency{Service: on, Condition: how.Condition})
		}
		sort.Slice(d.DependsOn, func(i, j int) bool { return d.DependsOn[i].Service < d.DependsOn[j].Service })
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return config.Name, out, nil
}

// addAbsent adds the declared services that have no container. They do not
// change the state of the project: starting only some services is normal.
func addAbsent(p *Project, declared []Declared, all []Container) {
	has := func(name string) bool {
		return slices.ContainsFunc(p.Services, func(s Service) bool { return s.Name == name && !s.Absent })
	}
	var absent []Service
	for _, d := range declared {
		if has(d.Name) {
			continue
		}
		s := Service{
			Name: d.Name, Health: Stopped, Reason: i18n.T("まだ作られていません", "not created yet"), Image: d.Image, Absent: true,
			Containers: []Container{}, DependsOn: []Dependency{}, Ports: []Port{}, Volumes: []Mount{},
			Networks: []string{}, Affects: []string{}, BlockedBy: []string{}, ClosedPorts: []int{},
		}
		if s.Conflict = nameConflict(all, p.Name, d); s.Conflict != nil {
			s.Reason = s.Conflict.Reason()
		}
		for _, on := range d.DependsOn {
			on.Missing = !has(on.Service)
			s.DependsOn = append(s.DependsOn, on)
		}
		absent = append(absent, s)
	}
	p.Services = append(p.Services, absent...)
	sort.Slice(p.Services, func(i, j int) bool { return p.Services[i].Name < p.Services[j].Name })
}
