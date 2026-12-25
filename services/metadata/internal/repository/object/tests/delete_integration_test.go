//go:build integration

package tests

func (s *ObjectRepositorySuite) TestDelete_AllowsNullCurrentVersionBlob() {
	s.mustRecreateObjectWithoutCurrentVersion(s.objectID(objectRoleActive), s.objectKey(objectRoleActive))
	s.Require().Equal(int64(1), s.MustCount("objects"))

	d, err := s.repo.Delete(s.Context(), s.bucketName(), s.objectKey(objectRoleActive), "")

	s.Require().NoError(err)
	s.Require().Equal(s.objectID(objectRoleActive), d.ObjectID)
	s.Require().Empty(d.BlobID)
	s.Require().Equal(int64(0), s.MustCount("objects"))
}

func (s *ObjectRepositorySuite) TestDelete_MarkersAndPermanentVersions() {
	ctx, bucket, key := s.Context(), s.bucketName(), s.objectKey(objectRoleActive)
	id := s.objectID(objectRoleActive)
	s.mustRecreateObjectWithoutCurrentVersion(id, key)
	s.MustExec("UPDATE buckets SET versioning_enabled=true WHERE name=$1", bucket)
	put := func(role string) string {
		v, _, err := s.repo.InsertVersion(ctx, id, s.blobID(role), 123, "etag", "text/plain")
		s.Require().NoError(err)
		s.Require().NoError(s.repo.SetCurrentVersion(ctx, id, v))
		return v
	}
	first, second := put("one"), put("two")
	marker, err := s.repo.Delete(ctx, bucket, key, "")
	s.Require().NoError(err)
	s.True(marker.DeleteMarker)
	s.Empty(marker.BlobID)
	again, err := s.repo.Delete(ctx, bucket, key, "")
	s.Require().NoError(err)
	s.NotEqual(marker.VersionID, again.VersionID)
	s.Equal(int64(0), s.MustCount("object_delete_outbox"))
	var used int64
	s.Require().NoError(s.MustQueryRow("SELECT sum(size_bytes) FROM versions").Scan(&used))
	s.Equal(int64(246), used)
	_, err = s.repo.GetMeta(ctx, bucket, key, "")
	s.Error(err)
	historical, err := s.repo.GetMeta(ctx, bucket, key, second)
	s.Require().NoError(err)
	s.Equal(s.blobID("two"), historical.BlobID)
	for _, v := range []string{marker.VersionID, again.VersionID} {
		d, err := s.repo.Delete(ctx, bucket, key, v)
		s.Require().NoError(err)
		s.True(d.DeleteMarker)
	}
	s.Equal(int64(0), s.MustCount("object_delete_outbox"))
	d, err := s.repo.Delete(ctx, bucket, key, second)
	s.Require().NoError(err)
	s.Equal(s.blobID("two"), d.BlobID)
	current, err := s.repo.GetMeta(ctx, bucket, key, "")
	s.Require().NoError(err)
	s.Equal(first, current.VersionID)
	var blob string
	var retired bool
	s.Require().NoError(s.MustQueryRow("SELECT blob_id,retire_object FROM object_delete_outbox WHERE version_id=$1", second).Scan(&blob, &retired))
	s.Equal(s.blobID("two"), blob)
	s.False(retired)
	_, err = s.repo.Delete(ctx, bucket, key, first)
	s.Require().NoError(err)
	s.Equal(int64(0), s.MustCount("objects"))
	s.Require().NoError(s.MustQueryRow("SELECT retire_object FROM object_delete_outbox WHERE version_id=$1", first).Scan(&retired))
	s.True(retired)
}

func (s *ObjectRepositorySuite) TestDelete_AllBlobsAndRecreation() {
	ctx, bucket, key := s.Context(), s.bucketName(), s.objectKey(objectRoleActive)
	id := s.objectID(objectRoleActive)
	s.mustRecreateObjectWithoutCurrentVersion(id, key)
	for _, role := range []string{"a", "b"} {
		v, _, err := s.repo.InsertVersion(ctx, id, s.blobID(role), 1, "etag", "x")
		s.Require().NoError(err)
		s.Require().NoError(s.repo.SetCurrentVersion(ctx, id, v))
	}
	s.MustExec("ALTER TABLE object_delete_outbox ADD CONSTRAINT reject_event CHECK (false)")
	_, err := s.repo.Delete(ctx, bucket, key, "")
	s.MustExec("ALTER TABLE object_delete_outbox DROP CONSTRAINT reject_event")
	s.Error(err)
	s.Equal(int64(2), s.MustCount("versions"))
	for range 2 {
		_, err = s.repo.Delete(ctx, bucket, key, "")
		s.Require().NoError(err)
	}
	s.Equal(int64(2), s.MustCount("object_delete_outbox"))
	s.Equal(int64(0), s.MustCount("versions"))
	newID, err := s.repo.UpsertObject(ctx, bucket, "", key)
	s.Require().NoError(err)
	s.NotEqual(id, newID)
	_, _, err = s.repo.InsertVersion(ctx, newID, s.blobID("a"), 1, "etag", "x")
	s.Error(err, "a late delete must never target a reused blob")
}
