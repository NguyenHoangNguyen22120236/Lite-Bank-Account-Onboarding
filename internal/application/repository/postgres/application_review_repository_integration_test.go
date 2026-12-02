package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/repository"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestIntegrationReviewRepositoryRoundTripAndUniqueness(t *testing.T) {
	pool, ctx := integrationPool(t)
	r, tx := NewApplicationRepository(pool), NewTransactor(pool)
	empty, reason := "", "  exact reason ✓  "
	for _, optionalReason := range []*string{nil, &empty, &reason} {
		app := fixture()
		app.Status = domain.ApplicationStatusPendingHumanReview
		require.NoError(t, r.Create(ctx, app))
		cleanupApplication(t, pool, app.ApplicationID)
		record := domain.ApplicationReview{
			Command:    domain.ReviewCommand{ApplicationID: app.ApplicationID, ReviewRequestID: uuid.New(), Decision: domain.HumanReviewApproved, Reason: optionalReason},
			ReviewedAt: time.Date(2026, 12, 1, 0, 0, 0, 123456000, time.UTC),
			Result:     domain.ReviewResult{ApplicationID: app.ApplicationID, DecisionAccepted: true, Status: domain.ApplicationStatusApproved},
		}
		// Roll back the test transaction so review rows never outlive their fixture.
		rollback := errors.New("test rollback")
		err := tx.WithinTx(ctx, func(txCtx context.Context) error {
			_, err := r.GetByIDForUpdate(txCtx, app.ApplicationID)
			require.NoError(t, err)
			require.NoError(t, r.InsertReview(txCtx, record))
			byRequest, err := r.GetReviewByRequestID(txCtx, record.Command.ReviewRequestID)
			require.NoError(t, err)
			require.Equal(t, record, byRequest)
			byApplication, err := r.GetReviewByApplicationID(txCtx, app.ApplicationID)
			require.NoError(t, err)
			require.Equal(t, record, byApplication)
			approved := app
			approved.Status, approved.UpdatedAt, approved.CompletedAt = record.Result.Status, record.ReviewedAt, &record.ReviewedAt
			_, err = r.UpdateStatus(txCtx, approved, app.Status)
			require.NoError(t, err)
			return rollback
		})
		require.ErrorIs(t, err, rollback)
		_, err = r.GetReviewByRequestID(ctx, record.Command.ReviewRequestID)
		require.ErrorIs(t, err, repository.ErrReviewNotFound)
		unchanged, err := r.GetByID(ctx, app.ApplicationID)
		require.NoError(t, err)
		require.Equal(t, app, unchanged, "rollback must preserve application lifecycle as well as removing the review")
	}
}

func TestIntegrationReviewRepositoryRequiresTransaction(t *testing.T) {
	pool, ctx := integrationPool(t)
	r := NewApplicationRepository(pool)
	err := r.InsertReview(ctx, domain.ApplicationReview{})
	require.ErrorIs(t, err, repository.ErrDatabase)
}

func TestIntegrationReviewRepositoryConstraints(t *testing.T) {
	for _, collision := range []string{"application", "global request ID", "decision result mismatch", "unaccepted result", "missing parent"} {
		t.Run(collision, func(t *testing.T) {
			pool, ctx := integrationPool(t)
			r, tx := NewApplicationRepository(pool), NewTransactor(pool)
			app, other := fixture(), fixture()
			require.NoError(t, r.Create(ctx, app))
			require.NoError(t, r.Create(ctx, other))
			cleanupApplication(t, pool, app.ApplicationID)
			cleanupApplication(t, pool, other.ApplicationID)
			record := domain.ApplicationReview{Command: domain.ReviewCommand{ApplicationID: app.ApplicationID, ReviewRequestID: uuid.New(), Decision: domain.HumanReviewApproved}, ReviewedAt: time.Now().UTC().Truncate(time.Microsecond), Result: domain.ReviewResult{ApplicationID: app.ApplicationID, DecisionAccepted: true, Status: domain.ApplicationStatusApproved}}
			rollback := errors.New("test rollback")
			err := tx.WithinTx(ctx, func(txCtx context.Context) error {
				_, err := r.GetByIDForUpdate(txCtx, app.ApplicationID)
				require.NoError(t, err)
				want := error(repository.ErrDatabase)
				switch collision {
				case "application", "global request ID":
					require.NoError(t, r.InsertReview(txCtx, record))
					want = repository.ErrReviewConflict
					if collision == "application" {
						record.Command.ReviewRequestID = uuid.New()
					} else {
						record.Command.ApplicationID, record.Result.ApplicationID = other.ApplicationID, other.ApplicationID
					}
				case "decision result mismatch":
					record.Result.Status = domain.ApplicationStatusRejected
				case "unaccepted result":
					record.Result.DecisionAccepted = false
				case "missing parent":
					record.Command.ApplicationID = uuid.New()
					record.Result.ApplicationID = record.Command.ApplicationID
				}
				require.ErrorIs(t, r.InsertReview(txCtx, record), want)
				return rollback
			})
			require.ErrorIs(t, err, rollback)
		})
	}
}

func TestIntegrationReviewRepositoryConcurrentPersistence(t *testing.T) {
	for _, identical := range []bool{true, false} {
		t.Run(map[bool]string{true: "identical requests", false: "competing bankers"}[identical], func(t *testing.T) {
			pool, ctx := integrationPool(t)
			r, tx := NewApplicationRepository(pool), NewTransactor(pool)
			app := fixture()
			app.Status = domain.ApplicationStatusPendingHumanReview
			require.NoError(t, r.Create(ctx, app))
			cleanupApplication(t, pool, app.ApplicationID)
			// Registered after parent cleanup so committed child rows are removed first.
			t.Cleanup(func() {
				cleanupCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				var exists bool
				if err := pool.QueryRow(cleanupCtx, "SELECT to_regclass('application_reviews') IS NOT NULL").Scan(&exists); err == nil && exists {
					_, err = pool.Exec(cleanupCtx, "DELETE FROM application_reviews WHERE application_id=$1", app.ApplicationID)
					require.NoError(t, err)
				}
			})
			first := domain.ApplicationReview{Command: domain.ReviewCommand{ApplicationID: app.ApplicationID, ReviewRequestID: uuid.New(), Decision: domain.HumanReviewApproved}, ReviewedAt: app.UpdatedAt.Add(time.Minute), Result: domain.ReviewResult{ApplicationID: app.ApplicationID, DecisionAccepted: true, Status: domain.ApplicationStatusApproved}}
			second := first
			if !identical {
				second.Command.ReviewRequestID, second.Command.Decision = uuid.New(), domain.HumanReviewRejected
				second.Result.Status = domain.ApplicationStatusRejected
			}
			start, results := make(chan struct{}), make(chan error, 2)
			for _, record := range []domain.ApplicationReview{first, second} {
				go func() {
					<-start
					results <- tx.WithinTx(ctx, func(txCtx context.Context) error {
						locked, err := r.GetByIDForUpdate(txCtx, app.ApplicationID)
						if err != nil {
							return err
						}
						existing, err := r.GetReviewByApplicationID(txCtx, app.ApplicationID)
						if err == nil {
							if existing.Command.ReviewRequestID == record.Command.ReviewRequestID {
								return nil
							}
							return repository.ErrReviewConflict
						}
						if !errors.Is(err, repository.ErrReviewNotFound) {
							return err
						}
						if err := r.InsertReview(txCtx, record); err != nil {
							return err
						}
						locked.Status, locked.UpdatedAt, locked.CompletedAt = record.Result.Status, record.ReviewedAt, &record.ReviewedAt
						if locked.Status == domain.ApplicationStatusRejected {
							step := domain.RejectedAtStepHumanReview
							locked.RejectedAtStep = &step
						}
						_, err = r.UpdateStatus(txCtx, locked, app.Status)
						return err
					})
				}()
			}
			close(start)
			successes, conflicts := 0, 0
			for range 2 {
				err := <-results
				if err == nil {
					successes++
				} else {
					require.ErrorIs(t, err, repository.ErrReviewConflict)
					conflicts++
				}
			}
			if identical {
				require.Equal(t, 2, successes)
			} else {
				require.Equal(t, 1, successes)
				require.Equal(t, 1, conflicts)
			}
			stored, err := r.GetReviewByApplicationID(ctx, app.ApplicationID)
			require.NoError(t, err)
			terminal, err := r.GetByID(ctx, app.ApplicationID)
			require.NoError(t, err)
			require.Equal(t, stored.Result.Status, terminal.Status)
			require.Equal(t, stored.ReviewedAt, terminal.UpdatedAt)
			require.Equal(t, &terminal.UpdatedAt, terminal.CompletedAt)
		})
	}
}
