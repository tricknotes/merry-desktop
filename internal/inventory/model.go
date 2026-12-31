// Package inventory turns what the engine reports into what the user thinks
// in: Compose projects with services, what is broken and why, and what is left
// over (F-31 to F-36). It holds no OS-dependent code.
package inventory

import (
	"slices"
	"time"

	"github.com/tricknotes/merry-desktop/internal/folders"
)

// Health is the state of a container, service or project.
type Health string

const (
	OK       Health = "ok"
	Starting Health = "starting"
	Warning  Health = "warning" // paused, or only partly running
	Failed   Health = "failed"
	Done     Health = "done" // a job that ended successfully
	Stopped  Health = "stopped"
)

// Snapshot is everything the windows show, except sizes.
type Snapshot struct {
	Projects []Project `json:"projects"`
	// Loose are the containers outside Compose.
	Loose    []Container `json:"loose"`
	Volumes  []Volume    `json:"volumes"`
	Networks []Network   `json:"networks"`
	Bridges  []Bridge    `json:"bridges"`
	Images   []Image     `json:"images"`
}

type Project struct {
	Name     string    `json:"name"`
	Health   Health    `json:"health"`
	Services []Service `json:"services"`
	// Dir is the folder the project was started from, "" if not known.
	Dir         string       `json:"dir"`
	ConfigFiles []string     `json:"configFiles"`
	Folder      folders.Info `json:"folder"`
	// Volumes and Networks are the names of those labeled with the project,
	// also when no container uses them.
	Volumes  []string `json:"volumes"`
	Networks []string `json:"networks"`
	// Needs are the projects this one is linked to, NeededBy the other way (F-41).
	Needs    []Need   `json:"needs"`
	NeededBy []string `json:"neededBy"`
	// LastUsed is when a container last ran (now, if one runs). Zero if unknown.
	LastUsed time.Time `json:"lastUsed"`
}

// Bridge is a container in the networks of several projects, such as a reverse
// proxy they share. It is not in a Compose file of theirs, and what goes
// through it stops with it.
type Bridge struct {
	ID        string `json:"id"`
	Container string `json:"container"`
	// Project is its own one, "" outside Compose.
	Project string `json:"project"`
	Health  Health `json:"health"`
	Status  string `json:"status"`
	// Projects are the others whose networks it is in.
	Projects []string `json:"projects"`
}

// Containers returns the containers of all services.
func (p Project) Containers() []Container {
	var out []Container
	for _, s := range p.Services {
		out = append(out, s.Containers...)
	}
	return out
}

// Active reports whether a container of the project is running.
func (p Project) Active() bool {
	for _, c := range p.Containers() {
		if c.Active() {
			return true
		}
	}
	return false
}

type Service struct {
	Name   string `json:"name"`
	Health Health `json:"health"`
	// Reason explains a state that is not OK, for people.
	Reason string `json:"reason"`
	// Unchecked: it runs, but there is no healthcheck and it listens on no
	// port, so nothing is known about the program inside.
	Unchecked bool `json:"unchecked"`
	// ClosedPorts are the ports it usually listens on, if all are closed.
	ClosedPorts []int `json:"closedPorts"`
	// Conflict: another container or program has the port or name it needs.
	Conflict   *Conflict   `json:"conflict"`
	Image      string      `json:"image"`
	Containers []Container `json:"containers"`
	// Absent: the Compose file has the service, but it has no container.
	Absent    bool         `json:"absent"`
	DependsOn []Dependency `json:"dependsOn"`
	Ports     []Port       `json:"ports"`
	Volumes   []Mount      `json:"volumes"`
	Networks  []string     `json:"networks"`
	// HostNetwork: the service uses the network of the host, so it publishes
	// ports without the engine knowing.
	HostNetwork bool `json:"hostNetwork"`
	// Affects are the services that depend on this one, directly or not.
	Affects []string `json:"affects"`
	// BlockedBy are failed services this one depends on, directly or not.
	BlockedBy []string `json:"blockedBy"`
}

type Dependency struct {
	Service string `json:"service"`
	// Condition is service_started, service_healthy or
	// service_completed_successfully.
	Condition string `json:"condition"`
	// Missing: no container of that service exists.
	Missing bool `json:"missing"`
}

type Container struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Project string `json:"project"`
	Service string `json:"service"`
	Image   string `json:"image"`
	ImageID string `json:"imageId"`
	State   string `json:"state"`  // as the engine says: running, exited, ...
	Status  string `json:"status"` // "Up 3 minutes (healthy)"
	Health  Health `json:"health"`
	Reason  string `json:"reason"`
	// Unchecked is as for a service.
	Unchecked bool      `json:"unchecked"`
	Output    string    `json:"output"` // what the last failed healthcheck printed
	OneOff    bool      `json:"oneOff"` // docker compose run
	ExitCode  int       `json:"exitCode"`
	Created   time.Time `json:"created"`
	Finished  time.Time `json:"finished"` // zero while running or never started
	Restarts  int       `json:"restarts"`
	Ports     []Port    `json:"ports"`
	Mounts    []Mount   `json:"mounts"`
	Networks  []string  `json:"networks"`
	Tty       bool      `json:"tty"`

	conflict *Conflict
	closed   []int
	env      []string
}

// HasEnv reports whether the container was made with a value for a variable.
func (c Container) HasEnv(name string) bool { return slices.Contains(c.env, name) }

// Active reports whether the container has a running process.
func (c Container) Active() bool {
	return c.State == "running" || c.State == "restarting" || c.State == "paused"
}

type Port struct {
	IP      string `json:"ip"`
	Public  int    `json:"public"` // 0: only inside the network
	Private int    `json:"private"`
	Proto   string `json:"proto"`
}

type Mount struct {
	Type     string `json:"type"` // volume, bind, tmpfs
	Name     string `json:"name"` // volume name
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly"`
}

type Volume struct {
	Name      string    `json:"name"`
	Short     string    `json:"short"` // the name in the Compose file
	Project   string    `json:"project"`
	Driver    string    `json:"driver"`
	Anonymous bool      `json:"anonymous"`
	Created   time.Time `json:"created"`
	UsedBy    []string  `json:"usedBy"` // container names
}

type Network struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Short    string    `json:"short"`
	Project  string    `json:"project"`
	Driver   string    `json:"driver"`
	BuiltIn  bool      `json:"builtIn"`
	Created  time.Time `json:"created"`
	UsedBy   []string  `json:"usedBy"`
	Projects []string  `json:"projects"` // projects with a container in it
}

type Image struct {
	ID      string    `json:"id"`
	Tags    []string  `json:"tags"`
	Project string    `json:"project"` // built by docker compose for this project
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
	UsedBy  []string  `json:"usedBy"`
}
