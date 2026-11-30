package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/repository"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestUpdateApplicationStatusValidationBeforeTransaction(t *testing.T) {
	step := domain.RejectedAtStepIdentityVerification
	for _, tc := range []struct {
		name, id         string
		expected, target domain.ApplicationStatus
		step             *domain.RejectedAtStep
		want             error
	}{
		{"empty ID", "", domain.ApplicationStatusPendingIdentityVerification, domain.ApplicationStatusPendingSanctionsScreening, nil, ErrInvalidApplicationID},
		{"malformed ID", "APP-001", domain.ApplicationStatusPendingIdentityVerification, domain.ApplicationStatusPendingSanctionsScreening, nil, ErrInvalidApplicationID},
		{"nil UUID", uuid.Nil.String(), domain.ApplicationStatusPendingIdentityVerification, domain.ApplicationStatusPendingSanctionsScreening, nil, ErrInvalidApplicationID},
		{"invalid expected", uuid.NewString(), "", domain.ApplicationStatusPendingSanctionsScreening, nil, domain.ErrInvalidStatusUpdate},
		{"invalid target", uuid.NewString(), domain.ApplicationStatusPendingIdentityVerification, "unknown", nil, domain.ErrInvalidStatusUpdate},
		{"missing rejection metadata", uuid.NewString(), domain.ApplicationStatusPendingIdentityVerification, domain.ApplicationStatusRejected, nil, domain.ErrInvalidStatusUpdate},
		{"unexpected rejection metadata", uuid.NewString(), domain.ApplicationStatusPendingIdentityVerification, domain.ApplicationStatusPendingSanctionsScreening, &step, domain.ErrInvalidStatusUpdate},
		{"review bypass", uuid.NewString(), domain.ApplicationStatusPendingHumanReview, domain.ApplicationStatusApproved, nil, domain.ErrInvalidStatusTransition},
		{"completion bypass", uuid.NewString(), domain.ApplicationStatusPendingAccountCreation, domain.ApplicationStatusCompleted, nil, domain.ErrInvalidStatusTransition},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx, repo := NewMockTransactor(t), NewMockUpdateApplicationStatusRepository(t)
			got, err := NewUpdateApplicationStatusService(tx, repo).UpdateApplicationStatus(context.Background(), tc.id, tc.expected, tc.target, tc.step)
			require.ErrorIs(t, err, tc.want)
			require.Empty(t, got)
		})
	}
}

func TestUpdateApplicationStatusCommitsProposedState(t *testing.T) {
	ctx := context.Background()
	txCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	now := time.Now().UTC().Add(-time.Minute)
	initial := domain.Application{ApplicationID: uuid.New(), RequestID: uuid.New(), Status: domain.ApplicationStatusPendingIdentityVerification, CreatedAt: now, UpdatedAt: now}
	step := domain.RejectedAtStepIdentityVerification
	tx, repo := NewMockTransactor(t), NewMockUpdateApplicationStatusRepository(t)
	committed := false
	tx.EXPECT().WithinTx(ctx, mock.Anything).RunAndReturn(func(_ context.Context, fn func(context.Context) error) error {
		err := fn(txCtx)
		if err == nil {
			committed = true
		}
		return err
	}).Once()
	lock := repo.EXPECT().GetByIDForUpdate(txCtx, initial.ApplicationID).Return(initial, nil).Once()
	var persisted domain.Application
	before := time.Now().UTC()
	write := repo.EXPECT().UpdateStatus(txCtx, mock.Anything, initial.Status).RunAndReturn(func(_ context.Context, app domain.Application, _ domain.ApplicationStatus) (domain.Application, error) {
		require.False(t, committed)
		want := initial
		want.Status, want.UpdatedAt, want.CompletedAt, want.RejectedAtStep = domain.ApplicationStatusRejected, app.UpdatedAt, &app.UpdatedAt, &step
		require.Equal(t, want, app)
		require.False(t, app.UpdatedAt.Before(before))
		require.False(t, app.UpdatedAt.After(time.Now()))
		// Match PostgreSQL's precision to check that the service returns the persisted result.
		persisted = app
		persisted.UpdatedAt = app.UpdatedAt.Truncate(time.Microsecond)
		completed := persisted.UpdatedAt
		persisted.CompletedAt = &completed
		return persisted, nil
	}).Once()
	mock.InOrder(lock, write)
	got, err := NewUpdateApplicationStatusService(tx, repo).UpdateApplicationStatus(ctx, initial.ApplicationID.String(), initial.Status, domain.ApplicationStatusRejected, &step)
	require.NoError(t, err)
	require.True(t, committed)
	require.Equal(t, persisted, got)
}

func TestUpdateApplicationStatusReplayAndStaleState(t *testing.T) {
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name            string
		current, target domain.ApplicationStatus
		want            error
	}{
		{"exact nonterminal replay", domain.ApplicationStatusPendingSanctionsScreening, domain.ApplicationStatusPendingSanctionsScreening, nil},
		{"exact terminal replay", domain.ApplicationStatusFailedTechnical, domain.ApplicationStatusFailedTechnical, nil},
		{"advanced beyond target", domain.ApplicationStatusApproved, domain.ApplicationStatusPendingSanctionsScreening, domain.ErrInvalidStatusTransition},
		{"competing terminal result", domain.ApplicationStatusFailedTechnical, domain.ApplicationStatusPendingSanctionsScreening, domain.ErrInvalidStatusTransition},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			txCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			app := domain.Application{ApplicationID: uuid.New(), Status: tc.current, CreatedAt: now, UpdatedAt: now}
			if app.Status.Terminal() {
				app.CompletedAt = &now
			}
			tx, repo := NewMockTransactor(t), NewMockUpdateApplicationStatusRepository(t)
			tx.EXPECT().WithinTx(ctx, mock.Anything).RunAndReturn(func(_ context.Context, fn func(context.Context) error) error { return fn(txCtx) }).Once()
			repo.EXPECT().GetByIDForUpdate(txCtx, app.ApplicationID).Return(app, nil).Once()
			got, err := NewUpdateApplicationStatusService(tx, repo).UpdateApplicationStatus(ctx, app.ApplicationID.String(), domain.ApplicationStatusPendingIdentityVerification, tc.target, nil)
			require.ErrorIs(t, err, tc.want)
			if tc.want == nil {
				require.Equal(t, app, got)
			} else {
				require.Empty(t, got)
			}
			// No UpdateStatus expectation: every path here must leave the row untouched.
		})
	}
}

func TestUpdateApplicationStatusPersistenceFailures(t *testing.T) {
	for _, tc := range []struct {
		name, stage string
		cause       error
	}{
		{"begin failure", "begin", repository.ErrDatabase},
		{"missing application", "lock", repository.ErrNotFound},
		{"read failure", "lock", repository.ErrDatabase},
		{"write failure", "write", repository.ErrDatabase},
		{"uncertain commit", "commit", repository.ErrDatabase},
		{"canceled lock", "lock", context.Canceled},
		{"lock deadline", "lock", context.DeadlineExceeded},
		{"canceled write", "write", context.Canceled},
		{"commit deadline", "commit", context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			txCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			now := time.Now().UTC().Add(-time.Minute)
			app := domain.Application{ApplicationID: uuid.New(), Status: domain.ApplicationStatusPendingIdentityVerification, CreatedAt: now, UpdatedAt: now}
			failure := fmt.Errorf("persistence: %w", tc.cause)
			tx, repo := NewMockTransactor(t), NewMockUpdateApplicationStatusRepository(t)
			tx.EXPECT().WithinTx(ctx, mock.Anything).RunAndReturn(func(_ context.Context, fn func(context.Context) error) error {
				if tc.stage == "begin" {
					return failure
				}
				err := fn(txCtx)
				if err != nil {
					return err
				}
				if tc.stage == "commit" {
					return failure
				}
				return nil
			}).Once()
			if tc.stage != "begin" {
				var lockErr error
				if tc.stage == "lock" {
					lockErr = failure
				}
				repo.EXPECT().GetByIDForUpdate(txCtx, app.ApplicationID).Return(app, lockErr).Once()
				if tc.stage == "write" || tc.stage == "commit" {
					var writeErr error
					if tc.stage == "write" {
						writeErr = failure
					}
					repo.EXPECT().UpdateStatus(txCtx, mock.Anything, app.Status).Return(app, writeErr).Once()
				}
			}
			got, err := NewUpdateApplicationStatusService(tx, repo).UpdateApplicationStatus(ctx, app.ApplicationID.String(), app.Status, domain.ApplicationStatusPendingSanctionsScreening, nil)
			require.ErrorIs(t, err, tc.cause)
			require.Empty(t, got, "must not return success state after transaction failure")
		})
	}
}
