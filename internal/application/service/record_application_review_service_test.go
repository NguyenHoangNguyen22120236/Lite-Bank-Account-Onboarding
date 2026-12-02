package service

import (
	"context"
	"testing"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/repository"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestRecordApplicationReviewCommitsBeforeReturningConfirmation(t *testing.T) {
	for _, stage := range []string{"success", "rejection", "begin", "lock", "insert", "update", "uncertain commit"} {
		t.Run(stage, func(t *testing.T) {
			command, _ := reviewFixture()
			if stage == "rejection" {
				command.Decision = domain.HumanReviewRejected
			}
			tx, repo := NewMockTransactor(t), NewMockRecordApplicationReviewRepository(t)
			committed := false
			ctx, txCtx := context.Background(), context.WithValue(context.Background(), struct{}{}, "transaction")
			tx.EXPECT().WithinTx(ctx, mock.Anything).RunAndReturn(func(_ context.Context, fn func(context.Context) error) error {
				if stage == "begin" {
					return repository.ErrDatabase
				}
				if err := fn(txCtx); err != nil {
					return err
				}
				if stage == "uncertain commit" {
					return repository.ErrDatabase
				}
				committed = true
				return nil
			}).Once()
			var written domain.ApplicationReview
			if stage != "begin" {
				lockErr := error(nil)
				if stage == "lock" {
					lockErr = repository.ErrDatabase
				}
				repo.EXPECT().GetByIDForUpdate(txCtx, command.ApplicationID).Return(domain.Application{ApplicationID: command.ApplicationID, Status: domain.ApplicationStatusPendingHumanReview}, lockErr).Once()
				if stage != "lock" {
					repo.EXPECT().GetReviewByRequestID(txCtx, command.ReviewRequestID).Return(domain.ApplicationReview{}, repository.ErrReviewNotFound).Once()
					repo.EXPECT().GetReviewByApplicationID(txCtx, command.ApplicationID).Return(domain.ApplicationReview{}, repository.ErrReviewNotFound).Once()
					repo.EXPECT().InsertReview(txCtx, mock.Anything).RunAndReturn(func(_ context.Context, record domain.ApplicationReview) error {
						require.False(t, committed)
						require.Equal(t, command, record.Command)
						written = record
						if stage == "insert" {
							return repository.ErrDatabase
						}
						return nil
					}).Once()
					if stage != "insert" {
						repo.EXPECT().UpdateStatus(txCtx, mock.Anything, domain.ApplicationStatusPendingHumanReview).RunAndReturn(func(_ context.Context, app domain.Application, _ domain.ApplicationStatus) (domain.Application, error) {
							require.False(t, committed)
							require.Equal(t, written.ReviewedAt, app.UpdatedAt)
							require.Equal(t, &app.UpdatedAt, app.CompletedAt)
							require.Equal(t, written.Result.Status, app.Status)
							if stage == "rejection" {
								step := domain.RejectedAtStepHumanReview
								require.Equal(t, &step, app.RejectedAtStep)
							} else {
								require.Nil(t, app.RejectedAtStep)
							}
							if stage == "update" {
								return domain.Application{}, repository.ErrDatabase
							}
							return app, nil
						}).Once()
					}
				}
			}

			got, err := NewRecordApplicationReviewService(tx, repo).RecordApplicationReview(ctx, command.ApplicationID.String(), command.ReviewRequestID.String(), command.Decision, nil)

			if stage == "success" || stage == "rejection" {
				require.NoError(t, err)
				require.True(t, committed)
				require.Equal(t, written, got)
			} else {
				require.ErrorIs(t, err, repository.ErrDatabase)
				require.Empty(t, got, "unconfirmed commit cannot return an accepted result")
			}
		})
	}
}

func TestRecordApplicationReviewReplayAndConflictsUnderParentLock(t *testing.T) {
	for _, scenario := range []string{"exact terminal replay", "changed payload", "competing request", "global request collision", "invalid state"} {
		t.Run(scenario, func(t *testing.T) {
			command, record := reviewFixture()
			ctx := context.Background()
			tx, repo := NewMockTransactor(t), NewMockRecordApplicationReviewRepository(t)
			tx.EXPECT().WithinTx(ctx, mock.Anything).RunAndReturn(func(_ context.Context, fn func(context.Context) error) error { return fn(ctx) }).Once()
			repo.EXPECT().GetByIDForUpdate(ctx, command.ApplicationID).Return(domain.Application{ApplicationID: command.ApplicationID, Status: domain.ApplicationStatusApproved, UpdatedAt: record.ReviewedAt, CompletedAt: &record.ReviewedAt}, nil).Once()
			want := error(domain.ErrConflictingReview)
			switch scenario {
			case "exact terminal replay":
				want = nil
				repo.EXPECT().GetReviewByRequestID(ctx, command.ReviewRequestID).Return(record, nil).Once()
			case "changed payload", "global request collision":
				if scenario == "changed payload" {
					record.Command.Decision = domain.HumanReviewRejected
				} else {
					record.Command.ApplicationID = uuid.New()
				}
				repo.EXPECT().GetReviewByRequestID(ctx, command.ReviewRequestID).Return(record, nil).Once()
			default:
				repo.EXPECT().GetReviewByRequestID(ctx, command.ReviewRequestID).Return(domain.ApplicationReview{}, repository.ErrReviewNotFound).Once()
				if scenario == "competing request" {
					record.Command.ReviewRequestID = uuid.New()
					repo.EXPECT().GetReviewByApplicationID(ctx, command.ApplicationID).Return(record, nil).Once()
				} else {
					want = domain.ErrInvalidReviewState
					repo.EXPECT().GetReviewByApplicationID(ctx, command.ApplicationID).Return(domain.ApplicationReview{}, repository.ErrReviewNotFound).Once()
				}
			}

			got, err := NewRecordApplicationReviewService(tx, repo).RecordApplicationReview(ctx, command.ApplicationID.String(), command.ReviewRequestID.String(), command.Decision, nil)

			require.ErrorIs(t, err, want)
			if want == nil {
				require.Equal(t, record, got)
			} else {
				require.Empty(t, got)
			}
		})
	}
}

func TestRecordApplicationReviewRejectsNonfinalDecisionBeforeTransaction(t *testing.T) {
	s := NewRecordApplicationReviewService(NewMockTransactor(t), NewMockRecordApplicationReviewRepository(t))

	got, err := s.RecordApplicationReview(context.Background(), uuid.NewString(), uuid.NewString(), "HUMAN_REVIEW_DECISION_PENDING", nil)

	require.ErrorIs(t, err, domain.ErrInvalidReview)
	require.Empty(t, got)
}
