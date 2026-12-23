package updater

import "time"

const (
	KindFull  = "full"
	KindDelta = "delta"

	FormatFullZip = "zip"
	FormatDelta   = "xfs-delta-v1"

	ChannelStable = "stable"
)

// Platform is the operating system and CPU architecture a release targets.
type Platform struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
}

// FileEntry describes one file in an immutable release payload.
type FileEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Artifact is a downloadable full archive or a delta archive.
type Artifact struct {
	ID             string `json:"id"`
	Kind           string `json:"kind"`
	Format         string `json:"format"`
	URL            string `json:"url"`
	Size           int64  `json:"size"`
	SHA256         string `json:"sha256"`
	FromReleaseID  string `json:"fromReleaseId,omitempty"`
	FromTreeDigest string `json:"fromTreeDigest,omitempty"`
}

// Release is one immutable version of one product.
type Release struct {
	ID          string      `json:"releaseId"`
	Version     string      `json:"version"`
	Channel     string      `json:"channel"`
	Platform    Platform    `json:"platform"`
	PublishedAt time.Time   `json:"publishedAt"`
	Notes       string      `json:"notes,omitempty"`
	TreeDigest  string      `json:"treeDigest"`
	Files       []FileEntry `json:"files"`
	Artifacts   []Artifact  `json:"artifacts"`
}

// Product is the unit shown in the update center.
type Product struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Summary          string    `json:"summary"`
	Kind             string    `json:"kind"`
	Channel          string    `json:"channel"`
	Platform         Platform  `json:"platform"`
	LaunchExecutable string    `json:"launchExecutable,omitempty"`
	Releases         []Release `json:"releases"`
}

// Catalog is the local equivalent of a published, signed release index.
type Catalog struct {
	SchemaVersion int       `json:"schemaVersion"`
	GeneratedAt   time.Time `json:"generatedAt"`
	Products      []Product `json:"products"`
}

// InstalledRecord records what is actually active for one product.
type InstalledRecord struct {
	ProductID   string    `json:"productId"`
	ReleaseID   string    `json:"releaseId"`
	Version     string    `json:"version"`
	TreeDigest  string    `json:"treeDigest"`
	Channel     string    `json:"channel"`
	Platform    Platform  `json:"platform"`
	Path        string    `json:"path"`
	InstalledAt time.Time `json:"installedAt"`
}

type State struct {
	SchemaVersion int                        `json:"schemaVersion"`
	Installed     map[string]InstalledRecord `json:"installed"`
	UpdatedAt     time.Time                  `json:"updatedAt"`
}

// PlanStep is one download + apply operation. A full plan has one step; a
// delta plan can contain several steps to walk the release graph.
type PlanStep struct {
	ArtifactID    string `json:"artifactId"`
	Kind          string `json:"kind"`
	FromReleaseID string `json:"fromReleaseId"`
	ToReleaseID   string `json:"toReleaseId"`
	Size          int64  `json:"size"`
	SHA256        string `json:"sha256"`
}

// Plan is an immutable recommendation returned by check and consumed by
// download/apply. The UI only displays it; the engine makes the decision.
type Plan struct {
	ID              string     `json:"id"`
	ProductID       string     `json:"productId"`
	FromReleaseID   string     `json:"fromReleaseId"`
	FromVersion     string     `json:"fromVersion"`
	TargetReleaseID string     `json:"targetReleaseId"`
	TargetVersion   string     `json:"targetVersion"`
	Mode            string     `json:"mode"`
	Steps           []PlanStep `json:"steps"`
	DownloadBytes   int64      `json:"downloadBytes"`
	FullBytes       int64      `json:"fullBytes"`
	SavedBytes      int64      `json:"savedBytes"`
	SavedPercent    int        `json:"savedPercent"`
	Repair          bool       `json:"repair,omitempty"`
	Notes           string     `json:"notes,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	ExpiresAt       time.Time  `json:"expiresAt"`
}

// JobView is the public progress record of one update operation.
type JobView struct {
	ID            string    `json:"id"`
	ProductID     string    `json:"productId"`
	State         string    `json:"state"`
	Stage         string    `json:"stage"`
	Message       string    `json:"message"`
	Mode          string    `json:"mode"`
	TargetVersion string    `json:"targetVersion"`
	Progress      float64   `json:"progress"`
	BytesDone     int64     `json:"bytesDone"`
	BytesTotal    int64     `json:"bytesTotal"`
	UsedFallback  bool      `json:"usedFallback"`
	StartedAt     time.Time `json:"startedAt"`
	FinishedAt    time.Time `json:"finishedAt,omitempty"`
}

type ProductView struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Summary          string   `json:"summary"`
	Kind             string   `json:"kind"`
	InstalledVersion string   `json:"installedVersion"`
	LatestVersion    string   `json:"latestVersion"`
	Status           string   `json:"status"`
	Path             string   `json:"path,omitempty"`
	Running          bool     `json:"running,omitempty"`
	PID              int      `json:"pid,omitempty"`
	Plan             *Plan    `json:"plan,omitempty"`
	Job              *JobView `json:"job,omitempty"`
	OwnedByUpdater   bool     `json:"ownedByUpdater,omitempty"`
}

// EnvironmentCheck is a runtime prerequisite that is not part of the product
// files themselves, such as the .NET runtime needed before XVoice can start.
type EnvironmentCheck struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Required         string `json:"required"`
	Installed        bool   `json:"installed"`
	InstalledVersion string `json:"installedVersion,omitempty"`
	Detail           string `json:"detail"`
	DownloadURL      string `json:"downloadUrl,omitempty"`
}

type Snapshot struct {
	Products      []ProductView      `json:"products"`
	Environment   []EnvironmentCheck `json:"environment,omitempty"`
	DataDir       string             `json:"dataDir"`
	Demo          bool               `json:"demo"`
	Mode          string             `json:"mode,omitempty"`
	SetupRequired bool               `json:"setupRequired,omitempty"`
	Busy          bool               `json:"busy"`
	UpdatedAt     time.Time          `json:"updatedAt"`
}

type DeltaMeta struct {
	SchemaVersion  int         `json:"schemaVersion"`
	FromReleaseID  string      `json:"fromReleaseId"`
	ToReleaseID    string      `json:"toReleaseId"`
	FromTreeDigest string      `json:"fromTreeDigest"`
	ToTreeDigest   string      `json:"toTreeDigest"`
	Deletes        []string    `json:"deletes"`
	Writes         []FileEntry `json:"writes"`
}
