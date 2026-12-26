package model

// Access identifies one catalog snapshot. An empty ObjectID means an absent key.
type Access struct {
	BucketID, OwnerID, ObjectID, VersionID string
	DeleteMarkerID                         string
	MarkerModifiedMS                       int64
}
