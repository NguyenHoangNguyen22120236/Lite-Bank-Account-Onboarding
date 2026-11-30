package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/repository"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestGetApplicationIdentityRejectsInvalidID(t *testing.T) {
	for _, id := range []string{"", "APP-001", uuid.Nil.String()} {
		t.Run(id, func(t *testing.T) {
			got, err := NewGetApplicationIdentityService(NewMockGetApplicationIdentityRepository(t)).GetApplicationIdentity(context.Background(), id)
			require.ErrorIs(t, err, ErrInvalidApplicationID)
			require.Nil(t, got)
		})
	}
}

func TestGetApplicationIdentityReturnsStoredValues(t *testing.T) {
	for _, present := range []bool{false, true} {
		t.Run(fmt.Sprintf("email present=%t", present), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			id := uuid.New()
			identity := serviceIdentity()
			identity.ApplicationID, identity.CreatedAt = id, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
			identity.IDExpiryDate = "2020-01-01" // Read persisted data without current eligibility checks.
			if !present {
				identity.Email = nil
			}
			want := *identity
			repo := NewMockGetApplicationIdentityRepository(t)
			repo.EXPECT().GetIdentity(ctx, id).Return(identity, nil).Once()
			got, err := NewGetApplicationIdentityService(repo).GetApplicationIdentity(ctx, id.String())
			require.NoError(t, err)
			require.Equal(t, &want, got)
			require.Equal(t, want, *identity)
		})
	}
}

func TestGetApplicationIdentityMissingAndFailures(t *testing.T) {
	for _, cause := range []error{nil, repository.ErrDatabase, context.Canceled, context.DeadlineExceeded} {
		t.Run(fmt.Sprint(cause), func(t *testing.T) {
			ctx := context.Background()
			id := uuid.New()
			repo := NewMockGetApplicationIdentityRepository(t)
			var wrapped error
			if cause != nil {
				wrapped = fmt.Errorf("read: %w", cause)
			}
			repo.EXPECT().GetIdentity(ctx, id).Return(nil, wrapped).Once()
			got, err := NewGetApplicationIdentityService(repo).GetApplicationIdentity(ctx, id.String())
			want := cause
			if want == nil {
				want = repository.ErrNotFound
			}
			require.ErrorIs(t, err, want)
			require.Nil(t, got)
		})
	}
}
