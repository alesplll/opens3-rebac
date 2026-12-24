//go:build integration

package tests

import (
	domainerrors "github.com/alesplll/grask/services/metadata/internal/errors/domain_errors"
	"github.com/alesplll/grask/services/metadata/internal/model"
)

func (s *ObjectRepositorySuite) TestList_ReturnsOnlyActiveCommittedBlobVersions() {
	s.mustRecreateListFixture()

	items, nextToken, isTruncated, err := s.repo.List(s.Context(), model.ObjectListBucket{Name: s.bucketName()}, s.objectPrefix(), "", 1)

	s.Require().NoError(err)
	s.Require().False(isTruncated)
	s.Require().Empty(nextToken)
	s.Require().Len(items, 1)
	s.Require().Equal(s.objectID(objectRoleActive), items[0].ObjectID)
	s.Require().Equal(s.versionID(objectRoleActive), items[0].VersionID)
	s.Require().Equal(s.objectKey(objectRoleActive), items[0].Key)
	s.Require().Equal(int64(3), s.MustCount("objects"))
	s.Require().Equal(int64(3), s.MustCount("versions"))
}

func (s *ObjectRepositorySuite) TestList_PaginatesLiteralUnicodePrefix() {
	const prefix = `тест/%_\`
	const firstKey = prefix + "a"
	const secondKey = prefix + "b"
	s.mustRecreateBucket(s.bucketID(), s.bucketName(), s.ownerID())
	for _, key := range []string{
		firstKey,
		secondKey,
		`тест/abc_\a`,
		`тест/%x\a`,
		`тест/%_a`,
	} {
		objectID := s.objectID(key)
		versionID := s.versionID(key)
		s.mustRecreateObject(objectID, s.bucketID(), key, nil, "active")
		s.mustRecreateVersion(versionID, objectID, strPtr(s.blobID(key)), 1, "etag", "text/plain", 1, "blob", "committed")
		s.mustSetCurrentVersion(objectID, versionID)
	}
	bucket := model.ObjectListBucket{Name: s.bucketName(), OwnerID: s.ownerID(), ID: s.bucketID()}

	items, token, truncated, err := s.repo.List(s.Context(), bucket, prefix, "", 1)
	s.Require().NoError(err)
	s.Require().True(truncated)
	s.Require().Equal(firstKey, token)
	s.Require().Len(items, 1)
	s.Require().Equal(firstKey, items[0].Key)

	items, token, truncated, err = s.repo.List(s.Context(), bucket, prefix, token, 1)
	s.Require().NoError(err)
	s.Require().False(truncated)
	s.Require().Empty(token)
	s.Require().Len(items, 1)
	s.Require().Equal(secondKey, items[0].Key)

	items, token, truncated, err = s.repo.List(s.Context(), bucket, prefix, secondKey, 1)
	s.Require().NoError(err)
	s.Require().False(truncated)
	s.Require().Empty(token)
	s.Require().Empty(items)
}

func (s *ObjectRepositorySuite) TestList_VerifiesBucketIdentityForEmptyPage() {
	s.mustRecreateBucket(s.bucketID(), s.bucketName(), s.ownerID())

	bucket := model.ObjectListBucket{Name: s.bucketName(), OwnerID: s.ownerID(), ID: s.bucketID()}
	items, token, truncated, err := s.repo.List(s.Context(), bucket, "", "", 1)
	s.Require().NoError(err)
	s.Require().Empty(items)
	s.Require().Empty(token)
	s.Require().False(truncated)

	wrongID := s.FixtureUUID(s.T().Name(), "wrong")
	for _, mismatch := range []model.ObjectListBucket{
		{Name: bucket.Name, OwnerID: wrongID, ID: bucket.ID},
		{Name: bucket.Name, OwnerID: bucket.OwnerID, ID: wrongID},
		{Name: bucket.Name, OwnerID: bucket.OwnerID},
		{Name: bucket.Name, ID: bucket.ID},
		{Name: bucket.Name, OwnerID: bucket.OwnerID, ID: "invalid"},
		{Name: bucket.Name + "-missing", OwnerID: bucket.OwnerID, ID: bucket.ID},
	} {
		items, token, truncated, err := s.repo.List(s.Context(), mismatch, "", "", 1)
		s.Require().ErrorIs(err, domainerrors.ErrBucketNotFound, "%+v", mismatch)
		s.Require().Nil(items)
		s.Require().Empty(token)
		s.Require().False(truncated)
	}
}
