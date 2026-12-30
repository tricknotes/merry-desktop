package inventory

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/tricknotes/merry-desktop/internal/dockerapi"
	"github.com/tricknotes/merry-desktop/internal/folders"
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

// PlanCleanup decides what to offer. places are the folders found for the
// names of projects that have no containers and no known folder.
func PlanCleanup(snap Snapshot, usage dockerapi.DiskUsage, places map[string][]string, now time.Time) Plan {
	volumeSize := map[string]int64{}
	for _, v := range usage.Volumes {
		if v.UsageData != nil {
			volumeSize[v.Name] = v.UsageData.Size
		}
	}
	imageShared := map[string]int64{}
	for _, i := range usage.Images {
		imageShared[i.ID] = max(i.SharedSize, 0)
	}
	volumes := map[string]Volume{}
	for _, v := range snap.Volumes {
		volumes[v.Name] = v
	}
	networks := map[string]Network{}
	for _, n := range snap.Networks {
		networks[n.Name] = n
	}
	volumeItem := func(v Volume) Item {
		size, ok := volumeSize[v.Name]
		if !ok {
			size = -1
		}
		return Item{Kind: KindVolume, ID: v.Name, Name: v.Name, Size: size, Data: true, Detail: createdDetail(v.Created, now)}
	}
	imageItem := func(i Image) Item {
		name := strings.Join(i.Tags, ", ")
		if name == "" {
			name = strings.TrimPrefix(i.ID, "sha256:")[:min(12, len(strings.TrimPrefix(i.ID, "sha256:")))]
		}
		return Item{Kind: KindImage, ID: i.ID, Name: name, Size: i.Size - imageShared[i.ID], Detail: createdDetail(i.Created, now)}
	}
	containerItem := func(c Container) Item {
		return Item{Kind: KindContainer, ID: c.ID, Name: c.Name, Size: -1, Detail: c.Status, Running: c.Active()}
	}

	taken := map[string]bool{} // an item is offered once
	take := func(g *Group, items ...Item) {
		for _, i := range items {
			key := string(i.Kind) + " " + i.ID
			if !taken[key] {
				taken[key] = true
				g.Items = append(g.Items, i)
			}
		}
	}
	// networksOf offers the networks only the project itself uses.
	networksOf := func(g *Group, p Project) {
		for _, name := range p.Networks {
			n := networks[name]
			others := slices.DeleteFunc(slices.Clone(n.UsedBy), func(user string) bool {
				return slices.ContainsFunc(p.Containers(), func(c Container) bool { return c.Name == user })
			})
			if len(others) == 0 {
				take(g, Item{Kind: KindNetwork, ID: n.ID, Name: n.Name, Size: -1})
			}
		}
	}

	gone := Section{ID: SectionGone, Preselect: true, Title: "フォルダがなくなったプロジェクト",
		Why: "Compose を起動したフォルダ(git worktree など)が、もうありません。"}
	unused := Section{ID: SectionUnused, Preselect: true, Title: "使われていないもの",
		Why: "どのコンテナも使っておらず、必要になれば自動で作り直されます。"}
	running := Section{ID: SectionRunning, Title: "フォルダがないのに動いているプロジェクト",
		Why: "選ぶと、停止してから削除します。"}
	review := Section{ID: SectionReview, Title: "確かめてから消すもの",
		Why: "使っていないようですが、必要かどうかはアプリには分かりません。"}

	for _, p := range snap.Projects {
		if p.Folder.State != folders.Missing {
			continue
		}
		g := Group{Title: p.Name, Project: p.Name, Detail: p.Dir}
		if used := agoDetail(p.LastUsed, now, "最後の使用"); used != "" && !p.Active() {
			g.Detail += "(" + used + ")"
		}
		own := map[string]bool{}
		for _, c := range p.Containers() {
			own[c.Name] = true
			take(&g, containerItem(c))
		}
		networksOf(&g, p)
		onlyOwn := func(users []string) bool {
			return !slices.ContainsFunc(users, func(u string) bool { return !own[u] })
		}
		for _, name := range p.Volumes {
			if v := volumes[name]; onlyOwn(v.UsedBy) {
				take(&g, volumeItem(v))
			}
		}
		// Anonymous volumes of its containers stay behind otherwise.
		for _, c := range p.Containers() {
			for _, m := range c.Mounts {
				if v, ok := volumes[m.Name]; ok && m.Type == "volume" && v.Anonymous && onlyOwn(v.UsedBy) {
					take(&g, volumeItem(v))
				}
			}
		}
		for _, i := range snap.Images {
			if i.Project == p.Name && onlyOwn(i.UsedBy) {
				take(&g, imageItem(i))
			}
		}
		if len(g.Items) == 0 {
			continue
		}
		if p.Active() {
			running.Groups = append(running.Groups, g)
		} else {
			gone.Groups = append(gone.Groups, g)
		}
	}

	cache := Group{Title: "ビルドキャッシュ", Detail: "次のビルドが、一度だけ遅くなります"}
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
		take(&cache, Item{Kind: KindBuildCache, ID: "all", Name: fmt.Sprintf("ビルドキャッシュ %d 件", cacheCount), Size: cacheSize})
	}
	dangling := Group{Title: "タグのないイメージ", Detail: "作り直されて、名前を失ったイメージです"}
	for _, i := range snap.Images {
		if len(i.Tags) == 0 && len(i.UsedBy) == 0 {
			take(&dangling, imageItem(i))
		}
	}
	anonymous := Group{Title: "匿名ボリューム", Detail: "名前をつけずに作られ、持ち主のコンテナがもうありません"}
	for _, v := range snap.Volumes {
		if v.Anonymous && len(v.UsedBy) == 0 {
			take(&anonymous, volumeItem(v))
		}
	}
	idleNetworks := Group{Title: "ネットワーク", Detail: "つながっているコンテナがありません。docker compose up で作り直されます"}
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
		g := Group{Title: "止まっているプロジェクト: " + p.Name, Project: p.Name, Detail: joinNonEmpty(agoDetail(p.LastUsed, now, "最後の使用"), p.Dir)}
		for _, c := range cs {
			take(&g, containerItem(c))
		}
		networksOf(&g, p)
		review.Groups = append(review.Groups, keep(g)...)
	}
	loose := Group{Title: "止まっているコンテナ", Detail: "7日以上前に止まった、Compose 以外のコンテナです"}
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
		g := Group{Title: "コンテナがないプロジェクトのボリューム: " + p.Name, Project: p.Name}
		switch {
		case p.Dir != "" && p.Folder.State == folders.Exists:
			g.Detail = "フォルダはあります: " + p.Dir
		case p.Dir != "":
			g.Detail = "フォルダがあるか確かめられません: " + p.Dir
		case len(places[p.Name]) > 0:
			g.Detail = "同じ名前のフォルダがあります: " + strings.Join(places[p.Name], "、")
		case places != nil:
			g.Detail = "同じ名前の Compose プロジェクトは、ホームフォルダに見つかりませんでした"
		}
		for _, name := range p.Volumes {
			if v := volumes[name]; len(v.UsedBy) == 0 {
				take(&g, volumeItem(v))
			}
		}
		review.Groups = append(review.Groups, keep(g)...)
	}
	named := Group{Title: "使われていないボリューム", Detail: "Compose 以外で作られた、名前つきのボリュームです"}
	for _, v := range snap.Volumes {
		if v.Project == "" && len(v.UsedBy) == 0 {
			take(&named, volumeItem(v))
		}
	}
	images := Group{Title: "使われていないイメージ", Detail: "必要になれば、もう一度 pull かビルドをします"}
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

func createdDetail(t, now time.Time) string { return agoDetail(t, now, "作成") }

func agoDetail(t, now time.Time, what string) string {
	if t.IsZero() || t.Unix() <= 0 {
		return ""
	}
	days := int(now.Sub(t).Hours() / 24)
	if days < 1 {
		return what + ": 今日"
	}
	return fmt.Sprintf("%s: %d 日前", what, days)
}

func joinNonEmpty(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), "、")
}
