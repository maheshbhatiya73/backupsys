package snapshot

type Snapshot interface {
	Path() string     // e.g., "X:\\"
	Cleanup() error   // unexpose and delete shadow
}
