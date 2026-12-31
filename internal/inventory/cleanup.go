package inventory

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/tricknotes/merry-desktop/internal/dockerapi"
	"github.com/tricknotes/merry-desktop/internal/folders"
	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// Kind is a kind of thing that can be removed.
type Kind string

const (
	KindContainer  Kind = "container"
	KindVolume     Kind = "volume"
	KindNetwork    Kind = "network"
	KindImage      Kind = "image"
	KindBuildCache Kind = "buildCache"
)

// Section names (F-34).
const (
	SectionGone    = "gone"    // the project folder does not exist any more
	SectionUnused  = "unused"  // nothing uses it, and nothing is lost
	SectionRunning = "running" // folder gone, but still running
	SectionReview  = "review"  // the user has to know
)

// unusedFor is how long a stopped container stays off the list.
const unusedFor = 7 * 24 * time.Hour

// Plan is what could be removed.
type Plan struct {
	Sections []Section `json:"sections"`
}

// Section is a reason to remove things.
type Section struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Why   string `json:"why"`
	// Preselect: the items start out selected.
	Preselect bool    `json:"preselect"`
	Groups    []Group `json:"groups"`
}

// Group is something the user decides about as one: a project, or a kind.
type Group struct {
	Title string `json:"title"`
	// Project is the Compose project the items belong to, "" if none.
	Project string `json:"project"`
	// Detail is the evidence: the folder, how long ago it was used.
	Detail string `json:"detail"`
	Items  []Item `json:"items"`
	// Kept are things of the project that are not offered: others use them.
	Kept []Kept `json:"kept"`
}

type Kept struct {
	Kind Kind   `json:"kind"`
	Name string `json:"name"`
	// UsedBy are the names of the containers of others.
	UsedBy []string `json:"usedBy"`
}

type Item struct {
	Kind Kind   `json:"kind"`
	ID   string `json:"id"` // what the engine removes it by
	Name string `json:"name"`
	// Size in bytes; -1 if not known.
	Size   int64  `json:"size"`
	Detail string `json:"detail"`
	// Data: removing it loses data that cannot be made again.
	Data bool `json:"data"`
	// Running: the container has to be stopped first.
	Running bool `json:"running"`
}

// Places are the folders found for project names.
type Places struct {
	Dirs map[string][]string
	// Complete: every folder was looked at. Otherwise a project that is not in
	// Dirs may still be somewhere.
	Complete bool
}

// planner collects what is offered.
type planner struct {
	snap        Snapshot
	now         time.Time
	volumeSize  map[string]int64
	imageShared map[string]int64
	volumes     map[string]Volume
	networks    map[string]Network
	taken       map[string]bool // an item is offered once
}

func newPlanner(snap Snapshot, usage dockerapi.DiskUsage, now time.Time) *planner {
	pl := &planner{
		snap: snap, now: now, volumeSize: map[string]int64{}, imageShared: map[string]int64{},
		volumes: map[string]Volume{}, networks: map[string]Network{}, taken: map[string]bool{},
	}
	for _, v := range usage.Volumes {
		if v.UsageData != nil {
			pl.volumeSize[v.Name] = v.UsageData.Size
		}
	}
	for _, i := range usage.Images {
		pl.imageShared[i.ID] = max(i.SharedSize, 0)
	}
	for _, v := range snap.Volumes {
		pl.volumes[v.Name] = v
	}
	for _, n := range snap.Networks {
		pl.networks[n.Name] = n
	}
	return pl
}

func (pl *planner) volume(v Volume) Item {
	size, ok := pl.volumeSize[v.Name]
	if !ok {
		size = -1
	}
	return Item{Kind: KindVolume, ID: v.Name, Name: v.Name, Size: size, Data: true, Detail: createdDetail(v.Created, pl.now)}
}

func (pl *planner) image(i Image) Item {
	item := Item{Kind: KindImage, ID: i.ID, Name: strings.Join(i.Tags, ", "), Size: i.Size - pl.imageShared[i.ID], Detail: createdDetail(i.Created, pl.now)}
	if item.Name == "" {
		id := strings.TrimPrefix(i.ID, "sha256:")
		item.Name = id[:min(12, len(id))]
		if i.Project != "" {
			item.Detail = joinNonEmpty(i18n.T(i.Project+" でビルド", "built by "+i.Project), item.Detail)
		}
	}
	if item.Size == 0 && i.Size > 0 {
		item.Detail = joinNonEmpty(item.Detail, i18n.T("中身はほかのイメージと共有", "shares its content with other images"))
	}
	return item
}

func (pl *planner) container(c Container) Item {
	return Item{Kind: KindContainer, ID: c.ID, Name: c.Name, Size: -1, Detail: c.Status, Running: c.Active()}
}

func (pl *planner) take(g *Group, items ...Item) {
	for _, i := range items {
		key := string(i.Kind) + " " + i.ID
		if !pl.taken[key] {
			pl.taken[key] = true
			g.Items = append(g.Items, i)
		}
	}
}

// networksOf offers the networks only the project itself uses.
func (pl *planner) networksOf(g *Group, p Project) {
	for _, name := range p.Networks {
		n := pl.networks[name]
		others := slices.DeleteFunc(slices.Clone(n.UsedBy), func(user string) bool {
			return slices.ContainsFunc(p.Containers(), func(c Container) bool { return c.Name == user })
		})
		if len(others) == 0 {
			pl.take(g, Item{Kind: KindNetwork, ID: n.ID, Name: n.Name, Size: -1})
		} else {
			g.Kept = append(g.Kept, Kept{KindNetwork, n.Name, others})
		}
	}
}

// everything offers all that belongs to the project and that nobody else uses.
func (pl *planner) everything(p Project) Group {
	g := Group{Title: p.Name, Project: p.Name, Detail: p.Dir}
	if used := agoDetail(p.LastUsed, pl.now, i18n.T("最後の使用", "last used")); used != "" && !p.Active() {
		g.Detail += i18n.Paren(used)
	}
	own := map[string]bool{}
	for _, c := range p.Containers() {
		own[c.Name] = true
		pl.take(&g, pl.container(c))
	}
	pl.networksOf(&g, p)
	onlyOwn := func(users []string) bool {
		return !slices.ContainsFunc(users, func(u string) bool { return !own[u] })
	}
	keep := func(kind Kind, name string, users []string) {
		others := slices.DeleteFunc(slices.Clone(users), func(u string) bool { return own[u] })
		g.Kept = append(g.Kept, Kept{kind, name, others})
	}
	for _, name := range p.Volumes {
		if v := pl.volumes[name]; onlyOwn(v.UsedBy) {
			pl.take(&g, pl.volume(v))
		} else {
			keep(KindVolume, v.Name, v.UsedBy)
		}
	}
	// Anonymous volumes of its containers stay behind otherwise.
	for _, c := range p.Containers() {
		for _, m := range c.Mounts {
			if v, ok := pl.volumes[m.Name]; ok && m.Type == "volume" && v.Anonymous && onlyOwn(v.UsedBy) {
				pl.take(&g, pl.volume(v))
			}
		}
	}
	for _, i := range pl.snap.Images {
		if i.Project != p.Name {
			continue
		}
		if onlyOwn(i.UsedBy) {
			pl.take(&g, pl.image(i))
		} else {
			keep(KindImage, strings.Join(i.Tags, ", "), i.UsedBy)
		}
	}
	return g
}

// PlanProject lists everything of one project, for a user who is done with
// it. ok is false if there is no such project.
func PlanProject(snap Snapshot, usage dockerapi.DiskUsage, name string, now time.Time) (g Group, ok bool) {
	i := slices.IndexFunc(snap.Projects, func(p Project) bool { return p.Name == name })
	if i < 0 {
		return Group{}, false
	}
	g = newPlanner(snap, usage, now).everything(snap.Projects[i])
	if g.Items == nil {
		g.Items = []Item{}
	}
	if g.Kept == nil {
		g.Kept = []Kept{}
	}
	return g, true
}

// PlanCleanup decides what to offer. places are the folders found for the
// names of projects that have no containers and no known folder; nil if
// nobody looked.
func PlanCleanup(snap Snapshot, usage dockerapi.DiskUsage, places *Places, now time.Time) Plan {
	pl := newPlanner(snap, usage, now)
	take, networksOf := pl.take, pl.networksOf
	volumes, volumeItem, imageItem, containerItem := pl.volumes, pl.volume, pl.image, pl.container

	gone := Section{ID: SectionGone, Preselect: true, Title: i18n.T("フォルダがなくなったプロジェクト", "Projects whose folder is gone"),
		Why: i18n.T("Compose を起動したフォルダ(git worktree など)が、もうありません。", "The folder that Compose was started from (such as a git worktree) does not exist any more.")}
	unused := Section{ID: SectionUnused, Preselect: true, Title: i18n.T("使われていないもの", "Unused"),
		Why: i18n.T("どのコンテナも使っておらず、必要になれば自動で作り直されます。", "No container uses these, and they are created again when needed.")}
	running := Section{ID: SectionRunning, Title: i18n.T("フォルダがないのに動いているプロジェクト", "Running projects whose folder is gone"),
		Why: i18n.T("選ぶと、停止してから削除します。", "If you pick these, they are stopped and then removed.")}
	review := Section{ID: SectionReview, Title: i18n.T("確かめてから消すもの", "Check before removing"),
		Why: i18n.T("使っていないようですが、必要かどうかはアプリには分かりません。", "These look unused, but the app cannot tell whether you need them.")}

	for _, p := range snap.Projects {
		if p.Folder.State != folders.Missing {
			continue
		}
		g := pl.everything(p)
		if len(g.Items) == 0 {
			continue
		}
		if p.Active() {
			running.Groups = append(running.Groups, g)
		} else {
			gone.Groups = append(gone.Groups, g)
		}
	}

	cache := Group{Title: i18n.T("ビルドキャッシュ", "Build cache"), Detail: i18n.T("次のビルドが、一度だけ遅くなります", "The next build is slower, once")}
	var cacheSize int64
	cacheCount := 0
	for _, b := range usage.BuildCache {
		if !b.InUse {
			cacheCount++
			if !b.Shared {
				cacheSize += b.Size
			}
		}
	}
	if cacheCount > 0 {
		take(&cache, Item{Kind: KindBuildCache, ID: "all", Name: fmt.Sprintf(i18n.T("%d 件", "entries: %d"), cacheCount), Size: cacheSize})
	}
	dangling := Group{Title: i18n.T("タグのないイメージ", "Untagged images"), Detail: i18n.T("作り直されて、名前を失ったイメージです", "They were replaced by a newer build and lost their name")}
	for _, i := range snap.Images {
		if len(i.Tags) == 0 && len(i.UsedBy) == 0 {
			take(&dangling, imageItem(i))
		}
	}
	anonymous := Group{Title: i18n.T("匿名ボリューム", "Anonymous volumes"), Detail: i18n.T("名前をつけずに作られ、持ち主のコンテナがもうありません", "They were created without a name, and their containers are gone")}
	for _, v := range snap.Volumes {
		if v.Anonymous && len(v.UsedBy) == 0 {
			take(&anonymous, volumeItem(v))
		}
	}
	idleNetworks := Group{Title: i18n.T("ネットワーク", "Networks"), Detail: i18n.T("つながっているコンテナがありません。docker compose up で作り直されます", "No container is connected. docker compose up creates them again")}
	for _, n := range snap.Networks {
		if n.Project != "" && len(n.UsedBy) == 0 {
			take(&idleNetworks, Item{Kind: KindNetwork, ID: n.ID, Name: n.Name, Size: -1})
		}
	}
	unused.Groups = keep(cache, dangling, anonymous, idleNetworks)

	for _, p := range snap.Projects {
		cs := p.Containers()
		if len(cs) == 0 || p.Active() || now.Sub(p.LastUsed) < unusedFor {
			continue
		}
		g := Group{Title: i18n.T("止まっているプロジェクト: ", "Stopped project: ") + p.Name, Project: p.Name, Detail: joinNonEmpty(agoDetail(p.LastUsed, now, i18n.T("最後の使用", "last used")), p.Dir)}
		for _, c := range cs {
			take(&g, containerItem(c))
		}
		networksOf(&g, p)
		review.Groups = append(review.Groups, keep(g)...)
	}
	loose := Group{Title: i18n.T("止まっているコンテナ", "Stopped containers"), Detail: i18n.T("7日以上前に止まった、Compose 以外のコンテナです", "Outside Compose, stopped at least 7 days ago")}
	for _, c := range snap.Loose {
		last := c.Finished
		if last.IsZero() {
			last = c.Created
		}
		if !c.Active() && now.Sub(last) >= unusedFor {
			take(&loose, containerItem(c))
		}
	}
	review.Groups = append(review.Groups, keep(loose)...)
	for _, p := range snap.Projects {
		if len(p.Containers()) > 0 {
			continue
		}
		g := Group{Title: i18n.T("コンテナがないプロジェクトのボリューム: ", "Volumes of a project without containers: ") + p.Name, Project: p.Name}
		switch {
		case p.Dir != "" && p.Folder.State == folders.Exists:
			g.Detail = i18n.T("フォルダはあります: ", "The folder exists: ") + p.Dir
		case p.Dir != "":
			g.Detail = i18n.T("フォルダがあるか確かめられません: ", "Cannot tell whether the folder exists: ") + p.Dir
		case places == nil:
		case len(places.Dirs[p.Name]) > 0:
			g.Detail = i18n.T("同じ名前のフォルダがあります: ", "There is a folder with the same name: ") + strings.Join(places.Dirs[p.Name], i18n.T("、", ", "))
		case !places.Complete:
			g.Detail = i18n.T("フォルダが多く、同じ名前のプロジェクトがあるかを探しきれませんでした", "There are too many folders to look for a project with the same name in all of them")
		default:
			g.Detail = i18n.T("同じ名前の Compose プロジェクトは、ホームフォルダに見つかりませんでした", "No Compose project with the same name was found in your home folder")
		}
		for _, name := range p.Volumes {
			if v := volumes[name]; len(v.UsedBy) == 0 {
				take(&g, volumeItem(v))
			}
		}
		review.Groups = append(review.Groups, keep(g)...)
	}
	named := Group{Title: i18n.T("使われていないボリューム", "Unused volumes"), Detail: i18n.T("Compose 以外で作られた、名前つきのボリュームです", "Named volumes that were created outside Compose")}
	for _, v := range snap.Volumes {
		if v.Project == "" && len(v.UsedBy) == 0 {
			take(&named, volumeItem(v))
		}
	}
	images := Group{Title: i18n.T("使われていないイメージ", "Unused images"), Detail: i18n.T("必要になれば、もう一度 pull かビルドをします", "They are pulled or built again when needed")}
	for _, i := range snap.Images {
		if len(i.UsedBy) == 0 {
			take(&images, imageItem(i))
		}
	}
	review.Groups = append(review.Groups, keep(named, images)...)

	plan := Plan{Sections: []Section{}}
	for _, s := range []Section{gone, unused, running, review} {
		if len(s.Groups) > 0 {
			plan.Sections = append(plan.Sections, s)
		}
	}
	return plan
}

func keep(groups ...Group) []Group {
	var out []Group
	for _, g := range groups {
		if len(g.Items) > 0 {
			sort.SliceStable(g.Items, func(i, j int) bool {
				a, b := g.Items[i], g.Items[j]
				return a.Kind == b.Kind && a.Size > b.Size
			})
			out = append(out, g)
		}
	}
	return out
}

func createdDetail(t, now time.Time) string { return agoDetail(t, now, i18n.T("作成", "created")) }

func agoDetail(t, now time.Time, what string) string {
	if t.IsZero() || t.Unix() <= 0 {
		return ""
	}
	days := int(now.Sub(t).Hours() / 24)
	if days < 1 {
		return what + i18n.T(": 今日", ": today")
	}
	return what + ": " + i18n.T(fmt.Sprintf("%d 日前", days), i18n.Count(days, "day")+" ago")
}

func joinNonEmpty(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), i18n.T("、", ", "))
}
