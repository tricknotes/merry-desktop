package inventory

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tricknotes/merry-desktop/internal/dockerapi"
	"github.com/tricknotes/merry-desktop/internal/folders"
	"github.com/tricknotes/merry-desktop/internal/i18n"
	"github.com/tricknotes/merry-desktop/internal/snapshots"
)

// The data of a project is saved and put back through the engine (F-44): a
// container of the app's own, made from an image the project already uses,
// holds the volume while its files are copied. Nothing is pulled.

// ProjectData is what can be saved of a project, and what was.
type ProjectData struct {
	Volumes []DataVolume `json:"volumes"`
	// Others are places with data that are not saved.
	Others    []Mount         `json:"others"`
	Snapshots []SavedSnapshot `json:"snapshots"`
}

type DataVolume struct {
	Name     string   `json:"name"`
	Short    string   `json:"short"`
	Services []string `json:"services"`
	Image    string   `json:"image"`

	images []string // that can hold the volume; the ones of its users first
}

// SavedSnapshot is a snapshot, seen from one project.
type SavedSnapshot struct {
	snapshots.Snapshot
	Size int64 `json:"size"`
	// Warnings say what to know before going back to it.
	Warnings []string `json:"warnings"`
	// Usable: the project has a volume that is in it.
	Usable bool `json:"usable"`
}

// SnapshotStep tells how far saving or going back is.
type SnapshotStep struct {
	Text  string `json:"text"`
	Bytes int64  `json:"bytes"`
}

const (
	helperTarget = "/merry-data"
	tidyTime     = time.Minute
)

// SnapshotKey is shared by the worktrees of a repository.
func SnapshotKey(p Project) string {
	if p.Folder.State == folders.Exists && p.Dir != "" {
		return p.Folder.Shared(p.Dir)
	}
	return "project:" + p.Name
}

// dataOf finds the volumes of a project that can be saved: those with a name
// in its Compose file that a container has.
func dataOf(snap Snapshot, p Project) ProjectData {
	d := ProjectData{Volumes: []DataVolume{}, Others: []Mount{}, Snapshots: []SavedSnapshot{}}
	var all []string // images
	for _, c := range p.Containers() {
		all = union(all, []string{c.ImageID})
	}
	for _, s := range p.Services {
		for _, c := range s.Containers {
			for _, m := range c.Mounts {
				i := slices.IndexFunc(snap.Volumes, func(v Volume) bool { return m.Type == "volume" && v.Name == m.Name })
				if i < 0 || snap.Volumes[i].Project != p.Name || snap.Volumes[i].Anonymous {
					if !m.ReadOnly && m.Type != "tmpfs" && !slices.ContainsFunc(d.Others, func(o Mount) bool { return o.Source == m.Source && o.Target == m.Target }) {
						d.Others = append(d.Others, m)
					}
					continue
				}
				j := slices.IndexFunc(d.Volumes, func(v DataVolume) bool { return v.Name == m.Name })
				if j < 0 {
					j = len(d.Volumes)
					d.Volumes = append(d.Volumes, DataVolume{Name: m.Name, Short: snap.Volumes[i].Short, Image: c.Image})
				}
				v := &d.Volumes[j]
				v.Services = union(v.Services, []string{s.Name})
				v.images = union(v.images, []string{c.ImageID})
			}
		}
	}
	for i := range d.Volumes {
		d.Volumes[i].images = union(d.Volumes[i].images, all)
	}
	slices.SortFunc(d.Volumes, func(a, b DataVolume) int { return strings.Compare(a.Short, b.Short) })
	return d
}

func seenFrom(d ProjectData, x snapshots.Snapshot) SavedSnapshot {
	s := SavedSnapshot{Snapshot: x, Size: x.Size(), Warnings: []string{}}
	for _, v := range x.Volumes {
		i := slices.IndexFunc(d.Volumes, func(w DataVolume) bool { return w.Short == v.Short })
		if i < 0 {
			s.Warnings = append(s.Warnings, fmt.Sprintf(i18n.T("このプロジェクトにはボリューム %s がないので、これは戻しません", "This project has no volume %s, so that one is not restored"), v.Short))
			continue
		}
		s.Usable = true
		if now := d.Volumes[i].Image; v.Image != "" && v.Image != now && !builtHere(v.Image, now) {
			s.Warnings = append(s.Warnings, fmt.Sprintf(i18n.T("%s は、保存したときは %s、いまは %s が使っています。版が違うと、読めないことがあります", "%s was used by %s when it was saved, and is used by %s now. Another version may not be able to read it"), v.Short, v.Image, now))
		}
	}
	return s
}

// builtHere: compose names what it builds <project>-<service>, so the name
// differs between worktrees.
func builtHere(a, b string) bool {
	return !strings.ContainsAny(a+b, ":/") && a[strings.LastIndex(a, "-")+1:] == b[strings.LastIndex(b, "-")+1:]
}

func (m *Manager) dataOfProject(ctx context.Context, name string) (Snapshot, Project, ProjectData, error) {
	if m.Snapshots == nil {
		return Snapshot{}, Project{}, ProjectData{}, errors.New(i18n.T("データの保存先がありません", "There is no place to save data"))
	}
	snap, err := m.Load(ctx)
	if err != nil {
		return snap, Project{}, ProjectData{}, err
	}
	i := slices.IndexFunc(snap.Projects, func(p Project) bool { return p.Name == name })
	if i < 0 {
		return snap, Project{}, ProjectData{}, fmt.Errorf(i18n.T("プロジェクト %s がありません", "There is no project %s"), name)
	}
	p := snap.Projects[i]
	d := dataOf(snap, p)
	saved, err := m.Snapshots.List(SnapshotKey(p))
	for _, x := range saved {
		d.Snapshots = append(d.Snapshots, seenFrom(d, x))
	}
	return snap, p, d, err
}

// ProjectData lists the volumes of a project and its snapshots.
func (m *Manager) ProjectData(ctx context.Context, project string) (ProjectData, error) {
	_, _, d, err := m.dataOfProject(ctx, project)
	return d, err
}

// SaveSnapshot copies the volumes (by their short names, all if none is given)
// of a project. The containers that use them stop meanwhile. name "" is the
// time.
func (m *Manager) SaveSnapshot(ctx context.Context, project, name string, volumes []string, tell func(SnapshotStep)) (saved snapshots.Snapshot, err error) {
	m.snapshotting.Lock()
	defer m.snapshotting.Unlock()
	snap, p, d, err := m.dataOfProject(ctx, project)
	if err != nil {
		return saved, err
	}
	if name = strings.TrimSpace(name); name == "" {
		name = m.now().Local().Format("2006-01-02 15:04:05")
	}
	if slices.ContainsFunc(d.Snapshots, func(x SavedSnapshot) bool { return x.Name == name }) {
		return saved, fmt.Errorf(i18n.T("「%s」という名前は、もう使っています", "The name \"%s\" is already taken"), name)
	}
	picked := d.Volumes
	if len(volumes) > 0 {
		picked = nil
		for _, short := range volumes {
			i := slices.IndexFunc(d.Volumes, func(v DataVolume) bool { return v.Short == short })
			if i < 0 {
				return saved, fmt.Errorf(i18n.T("%s に、保存できるボリューム %s はありません", "%s has no volume %s that can be saved"), project, short)
			}
			picked = append(picked, d.Volumes[i])
		}
	}
	if len(picked) == 0 {
		return saved, errors.New(i18n.T("保存できるボリュームがありません(Compose ファイルで名前を付けたボリュームだけを保存します)", "There is no volume that can be saved (only volumes named in the Compose file can)"))
	}
	err = m.use(ctx, func(c *connection) error {
		return quiet(ctx, c.client, snap, p, picked, tell, func() error {
			saved, err = m.copyOut(ctx, c.client, p, name, false, picked, tell)
			return err
		})
	})
	return saved, err
}

func (m *Manager) copyOut(ctx context.Context, c *dockerapi.Client, p Project, name string, auto bool, volumes []DataVolume, tell func(SnapshotStep)) (snapshots.Snapshot, error) {
	w, err := m.Snapshots.Create(snapshots.Snapshot{
		Name: name, Created: m.now(), Key: SnapshotKey(p), Project: p.Name, Dir: p.Dir, Auto: auto,
	})
	if err != nil {
		return snapshots.Snapshot{}, err
	}
	defer w.Abort()
	for _, v := range volumes {
		err := withHelper(ctx, c, v, v.images[0], nil, func(id string) error {
			tar, err := c.ReadArchive(ctx, id, helperTarget)
			if err != nil {
				return err
			}
			defer tar.Close()
			return w.Add(v.Short, v.Image, tar, every(tell, i18n.T(v.Short+" を保存しています", "Saving "+v.Short)))
		})
		if err != nil {
			return snapshots.Snapshot{}, fmt.Errorf(i18n.T("%s を保存できませんでした: %w", "Could not save %s: %w"), v.Short, err)
		}
	}
	return w.Commit()
}

// RestoreSnapshot puts the volumes of a snapshot back into a project, which may
// be another worktree. What is there now is saved first, as a snapshot of its
// own; the one before is dropped.
func (m *Manager) RestoreSnapshot(ctx context.Context, project, id string, tell func(SnapshotStep)) error {
	m.snapshotting.Lock()
	defer m.snapshotting.Unlock()
	snap, p, d, err := m.dataOfProject(ctx, project)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(d.Snapshots, func(x SavedSnapshot) bool { return x.ID == id })
	if i < 0 {
		return errors.New(i18n.T("その保存はもうありません", "That snapshot does not exist any more"))
	}
	x := d.Snapshots[i]
	if !x.Usable {
		return errors.New(i18n.T("この保存にあるボリュームは、このプロジェクトにありません", "This project has none of the volumes in this snapshot"))
	}
	var targets []DataVolume
	from := map[string]snapshots.Volume{}
	for _, v := range x.Volumes {
		if j := slices.IndexFunc(d.Volumes, func(w DataVolume) bool { return w.Short == v.Short }); j >= 0 {
			targets, from[v.Short] = append(targets, d.Volumes[j]), v
			step(tell, i18n.T("保存した "+v.Short+" を確かめています", "Checking the saved "+v.Short))
			if err := m.Snapshots.Verify(x.Snapshot, v); err != nil {
				return err
			}
		}
	}
	return m.use(ctx, func(c *connection) error {
		return quiet(ctx, c.client, snap, p, targets, tell, func() error {
			before, err := m.copyOut(ctx, c.client, p, snapshots.AutoName(), true, targets, tell)
			if err != nil {
				return fmt.Errorf(i18n.T("いまのデータを保存できなかったので、巻き戻しませんでした: %w", "Nothing was restored, because the current data could not be saved: %w"), err)
			}
			for n, v := range targets {
				step(tell, i18n.T(v.Short+" を巻き戻しています", "Restoring "+v.Short))
				changed, err := m.copyIn(ctx, c.client, v, x.Snapshot, from[v.Short])
				if err == nil {
					continue
				}
				err = fmt.Errorf(i18n.T("%s を巻き戻せませんでした: %w", "Could not restore %s: %w"), v.Short, err)
				if changed {
					n++
				}
				if n > 0 {
					step(tell, i18n.T("もとのデータに戻しています", "Putting the original data back"))
				}
				// Also when the user gave up: half of the data is worse.
				ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Hour)
				defer cancel()
				for k, w := range targets[:n] {
					if _, again := m.copyIn(ctx, c.client, w, before, before.Volumes[k]); again != nil {
						return fmt.Errorf(i18n.T("%w\n%s をもとのデータにも戻せませんでした: %w\nもとのデータは「%s」に残っています", "%w\nCould not put the original data of %s back either: %w\nThe original data is still in \"%s\""), err, w.Short, again, snapshots.AutoName())
					}
				}
				if again := m.Snapshots.Remove(before); again != nil {
					m.log().Warn("remove the snapshot of what is there now", "err", again)
				}
				return fmt.Errorf(i18n.T("%w\nデータは、巻き戻す前のままです", "%w\nThe data is as it was before"), err)
			}
			for _, old := range d.Snapshots {
				if old.Auto && old.Project == p.Name && old.ID != x.ID {
					if err := m.Snapshots.Remove(old.Snapshot); err != nil {
						m.log().Warn("remove the snapshot before the last one", "err", err)
					}
				}
			}
			return nil
		})
	})
}

// RemoveSnapshot deletes a snapshot of the project.
func (m *Manager) RemoveSnapshot(ctx context.Context, project, id string) error {
	_, _, d, err := m.dataOfProject(ctx, project)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(d.Snapshots, func(x SavedSnapshot) bool { return x.ID == id })
	if i < 0 {
		return errors.New(i18n.T("その保存はもうありません", "That snapshot does not exist any more"))
	}
	return m.Snapshots.Remove(d.Snapshots[i].Snapshot)
}

// emptyVolume runs in the helper: everything goes, also hidden files.
const emptyVolume = `cd ` + helperTarget + ` && rm -rf ./* ./.[!.]* ./..?* && [ -z "$(ls -A)" ]`

// copyIn replaces what is in a volume. changed: it may not be as before.
func (m *Manager) copyIn(ctx context.Context, c *dockerapi.Client, v DataVolume, x snapshots.Snapshot, saved snapshots.Volume) (changed bool, err error) {
	f, err := m.Snapshots.Open(x, saved)
	if err != nil {
		return false, err
	}
	defer f.Close()
	// The engine only adds files to a volume. Emptying it needs a shell, which
	// the image of the service may not have.
	for _, image := range v.images {
		err = withHelper(ctx, c, v, image, []string{"sh", "-c", emptyVolume}, func(id string) error { return c.Run(ctx, id) })
		var answered *dockerapi.Error // the command did not start
		if changed = !errors.As(err, &answered); changed || ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "executable file not found") {
			return changed, errors.New(i18n.T("ボリュームを空にするためのシェル(sh)が、このプロジェクトのどのイメージにもありません", "None of the images of this project has the shell (sh) that is needed to empty the volume"))
		}
		return changed, fmt.Errorf(i18n.T("ボリュームを空にできませんでした: %w", "Could not empty the volume: %w"), err)
	}
	return true, withHelper(ctx, c, v, v.images[0], nil, func(id string) error { return c.WriteArchive(ctx, id, "/", f) })
}

func withHelper(ctx context.Context, c *dockerapi.Client, v DataVolume, image string, command []string, f func(id string) error) (err error) {
	id, err := c.CreateHelper(ctx, dockerapi.Helper{
		Name: "merry-snapshot-" + strings.ToLower(rand.Text()[:10]), Image: image, Volume: v.Name, Target: helperTarget, Command: command,
	})
	if err != nil {
		return err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tidyTime)
		defer cancel()
		err = errors.Join(err, c.RemoveHelper(ctx, id))
	}()
	return f(id)
}

// quiet stops the containers that use the volumes while f runs, and starts them
// again in order, whatever happens.
func quiet(ctx context.Context, c *dockerapi.Client, snap Snapshot, p Project, volumes []DataVolume, tell func(SnapshotStep), f func() error) (err error) {
	uses := func(ctr Container) bool {
		return ctr.Active() && slices.ContainsFunc(ctr.Mounts, func(mt Mount) bool {
			return mt.Type == "volume" && slices.ContainsFunc(volumes, func(v DataVolume) bool { return v.Name == mt.Name })
		})
	}
	var others []Container // of another project, or of none
	stopped := map[string]bool{}
	for _, q := range snap.Projects {
		if q.Name != p.Name {
			others = append(others, q.Containers()...)
		}
	}
	others = slices.DeleteFunc(append(others, snap.Loose...), func(ctr Container) bool { return !uses(ctr) })
	levels := startOrder(p.Services)
	if slices.ContainsFunc(p.Containers(), func(ctr Container) bool { return ctr.OneOff && uses(ctr) }) {
		return errors.New(i18n.T("docker compose run のコンテナがボリュームを使っています。終わらせてから、もう一度試してください", "A docker compose run container is using the volume. End it and try again"))
	}

	defer func() {
		// Also after the user gave up: what ran before runs again.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), waitLimit+tidyTime)
		defer cancel()
		if len(stopped) > 0 {
			step(tell, i18n.T("止めたサービスを起動しています", "Starting the stopped services"))
		}
		var errs []error
		for i, level := range levels {
			waiting := slices.ContainsFunc(level, func(s Service) bool {
				return slices.ContainsFunc(s.Containers, func(ctr Container) bool { return stopped[ctr.ID] })
			})
			if i > 0 && waiting {
				// They ran before, so they start even if a dependency is not well.
				_ = waitFor(ctx, c, p.Services, level)
			}
			errs = append(errs, eachContainer(level, func(string) bool { return true }, func(ctr Container) error {
				if !stopped[ctr.ID] {
					return nil
				}
				return c.StartContainer(ctx, ctr.ID)
			}))
		}
		for _, ctr := range others {
			if stopped[ctr.ID] {
				errs = append(errs, c.StartContainer(ctx, ctr.ID))
			}
		}
		if again := errors.Join(errs...); again != nil {
			err = errors.Join(err, fmt.Errorf(i18n.T("止めたサービスを起動できませんでした: %w", "Could not start the stopped services again: %w"), again))
		}
	}()

	step(tell, i18n.T("ボリュームを使うサービスを止めています", "Stopping the services that use the volumes"))
	var mu sync.Mutex
	stop := func(ctr Container) error {
		if !uses(ctr) {
			return nil
		}
		mu.Lock()
		stopped[ctr.ID] = true
		mu.Unlock()
		return c.StopContainer(ctx, ctr.ID)
	}
	for _, ctr := range others {
		if err := stop(ctr); err != nil {
			return err
		}
	}
	for i := len(levels) - 1; i >= 0; i-- {
		if err := eachContainer(levels[i], func(string) bool { return true }, stop); err != nil {
			return err
		}
	}
	return f()
}

func step(tell func(SnapshotStep), text string) {
	if tell != nil {
		tell(SnapshotStep{Text: text})
	}
}

// every passes the progress of a copy on, a few times a second.
func every(tell func(SnapshotStep), text string) func(int64) {
	if tell == nil {
		return nil
	}
	tell(SnapshotStep{Text: text})
	last := time.Now()
	return func(n int64) {
		if time.Since(last) > 300*time.Millisecond {
			last = time.Now()
			tell(SnapshotStep{Text: text, Bytes: n})
		}
	}
}
