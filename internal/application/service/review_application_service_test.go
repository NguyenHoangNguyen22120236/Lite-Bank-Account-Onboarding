package service

import (
	"context"
	"testing"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/repository"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func reviewFixture() (domain.ReviewCommand, domain.ApplicationReview) {
	command := domain.ReviewCommand{ApplicationID: uuid.New(), ReviewRequestID: uuid.New(), Decision: domain.HumanReviewApproved}
	record := domain.ApplicationReview{Command: command, ReviewedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Result: domain.ReviewResult{ApplicationID: command.ApplicationID, DecisionAccepted: true, Status: domain.ApplicationStatusApproved}}
	return command, record
}

func TestReviewApplicationDurableReplayDoesNotRequireLiveWorkflow(t *testing.T) {
	command, record := reviewFixture()
	repo, updater := NewMockReviewApplicationRepository(t), NewMockReviewUpdater(t)
	repo.EXPECT().GetReviewByRequestID(mock.Anything, command.ReviewRequestID).Return(record, nil).Once()

	got, err := NewReviewApplicationService(repo, updater).ReviewApplication(context.Background(), command.ApplicationID.String(), command.ReviewRequestID.String(), command.Decision, command.Reason)

	require.NoError(t, err)
	require.Equal(t, record.Result, got, "return original result without querying a closed Workflow or changing timestamps")
}

func TestReviewApplicationRejectsInvalidInputBeforeDependencies(t *testing.T) {
	for _, invalid := range []string{"application", "request", "decision", "reason"} {
		t.Run(invalid, func(t *testing.T) {
			command, _ := reviewFixture()
			applicationID, requestID := command.ApplicationID.String(), command.ReviewRequestID.String()
			reason := "bad\x00reason"
			switch invalid {
			case "application":
				applicationID = "invalid"
			case "request":
				requestID = uuid.Nil.String()
			case "decision":
				command.Decision = "HUMAN_REVIEW_DECISION_PENDING"
			case "reason":
				command.Reason = &reason
			}
			s := NewReviewApplicationService(NewMockReviewApplicationRepository(t), NewMockReviewUpdater(t))
			_, err := s.ReviewApplication(context.Background(), applicationID, requestID, command.Decision, command.Reason)
			require.ErrorIs(t, err, domain.ErrInvalidReview)
		})
	}
}

func TestReviewApplicationConflictsAndIneligibleStatesSkipUpdate(t *testing.T) {
	for _, conflict := range []string{"changed decision", "changed reason presence", "other application", "competing request", "wrong state", "missing application", "read failure"} {
		t.Run(conflict, func(t *testing.T) {
			command, stored := reviewFixture()
			repo, updater := NewMockReviewApplicationRepository(t), NewMockReviewUpdater(t)
			want := error(domain.ErrConflictingReview)
			switch conflict {
			case "changed decision", "changed reason presence", "other application":
				switch conflict {
				case "changed decision":
					stored.Command.Decision = domain.HumanReviewRejected
				case "changed reason presence":
					empty := ""
					stored.Command.Reason = &empty
				case "other application":
					stored.Command.ApplicationID = uuid.New()
				}
				repo.EXPECT().GetReviewByRequestID(mock.Anything, command.ReviewRequestID).Return(stored, nil).Once()
			case "read failure":
				want = repository.ErrDatabase
				repo.EXPECT().GetReviewByRequestID(mock.Anything, command.ReviewRequestID).Return(domain.ApplicationReview{}, want).Once()
			default:
				repo.EXPECT().GetReviewByRequestID(mock.Anything, command.ReviewRequestID).Return(domain.ApplicationReview{}, repository.ErrReviewNotFound).Once()
				if conflict == "competing request" {
					stored.Command.ReviewRequestID = uuid.New()
					repo.EXPECT().GetReviewByApplicationID(mock.Anything, command.ApplicationID).Return(stored, nil).Once()
				} else {
					repo.EXPECT().GetReviewByApplicationID(mock.Anything, command.ApplicationID).Return(domain.ApplicationReview{}, repository.ErrReviewNotFound).Once()
					app, readErr := domain.Application{ApplicationID: command.ApplicationID, Status: domain.ApplicationStatusApproved}, error(nil)
					want = domain.ErrInvalidReviewState
					if conflict == "missing application" {
						readErr, want = repository.ErrNotFound, repository.ErrNotFound
					}
					repo.EXPECT().GetByID(mock.Anything, command.ApplicationID).Return(app, readErr).Once()
				}
			}
			_, err := NewReviewApplicationService(repo, updater).ReviewApplication(context.Background(), command.ApplicationID.String(), command.ReviewRequestID.String(), command.Decision, command.Reason)
			require.ErrorIs(t, err, want)
		})
	}
}

func TestReviewApplicationVerifiesDurablePayloadAfterUpdate(t *testing.T) {
	for _, outcome := range []string{"confirmed", "cached different payload", "no durable result", "lost update response but committed", "unavailable without commit", "inconsistent result", "post-read failure"} {
		t.Run(outcome, func(t *testing.T) {
			command, record := reviewFixture()
			repo, updater := NewMockReviewApplicationRepository(t), NewMockReviewUpdater(t)
			repo.EXPECT().GetReviewByRequestID(mock.Anything, command.ReviewRequestID).Return(domain.ApplicationReview{}, repository.ErrReviewNotFound).Once()
			repo.EXPECT().GetReviewByApplicationID(mock.Anything, command.ApplicationID).Return(domain.ApplicationReview{}, repository.ErrReviewNotFound).Once()
			repo.EXPECT().GetByID(mock.Anything, command.ApplicationID).Return(domain.Application{ApplicationID: command.ApplicationID, Status: domain.ApplicationStatusPendingHumanReview}, nil).Once()
			updateErr, lookupErr, want := error(nil), error(nil), error(nil)
			switch outcome {
			case "cached different payload":
				record.Command.Decision = domain.HumanReviewRejected
				want = domain.ErrConflictingReview
			case "no durable result":
				lookupErr, want = repository.ErrReviewNotFound, ErrReviewReconciliation
			case "lost update response but committed":
				updateErr = ErrReviewUnavailable
			case "unavailable without commit":
				updateErr, lookupErr, want = ErrReviewUnavailable, repository.ErrReviewNotFound, ErrReviewUnavailable
			case "inconsistent result":
				record.Result.DecisionAccepted = false
				want = ErrReviewReconciliation
			case "post-read failure":
				lookupErr, want = repository.ErrDatabase, repository.ErrDatabase
			}
			updater.EXPECT().UpdateReview(mock.Anything, command).RunAndReturn(func(ctx context.Context, _ domain.ReviewCommand) (domain.ReviewResult, error) {
				deadline, ok := ctx.Deadline()
				require.True(t, ok)
				require.InDelta(t, 10, time.Until(deadline).Seconds(), 0.5)
				return domain.ReviewResult{ApplicationID: command.ApplicationID, DecisionAccepted: true, Status: domain.ApplicationStatusApproved}, updateErr
			}).Once()
			repo.EXPECT().GetReviewByRequestID(mock.Anything, command.ReviewRequestID).Return(record, lookupErr).Once()

			got, err := NewReviewApplicationService(repo, updater).ReviewApplication(context.Background(), command.ApplicationID.String(), command.ReviewRequestID.String(), command.Decision, nil)

			require.ErrorIs(t, err, want)
			if want == nil {
				require.Equal(t, record.Result, got)
			} else {
				require.Empty(t, got)
			}
		})
	}
}

func TestReviewApplicationCancellationAfterUpdateDoesNotClaimRollback(t *testing.T) {
	command, _ := reviewFixture()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	repo, updater := NewMockReviewApplicationRepository(t), NewMockReviewUpdater(t)
	repo.EXPECT().GetReviewByRequestID(mock.Anything, command.ReviewRequestID).Return(domain.ApplicationReview{}, repository.ErrReviewNotFound).Once()
	repo.EXPECT().GetReviewByApplicationID(mock.Anything, command.ApplicationID).Return(domain.ApplicationReview{}, repository.ErrReviewNotFound).Once()
	repo.EXPECT().GetByID(mock.Anything, command.ApplicationID).Return(domain.Application{ApplicationID: command.ApplicationID, Status: domain.ApplicationStatusPendingHumanReview}, nil).Once()
	updater.EXPECT().UpdateReview(mock.Anything, command).RunAndReturn(func(context.Context, domain.ReviewCommand) (domain.ReviewResult, error) {
		cancel()
		return domain.ReviewResult{}, context.Canceled
	}).Once()

	got, err := NewReviewApplicationService(repo, updater).ReviewApplication(ctx, command.ApplicationID.String(), command.ReviewRequestID.String(), command.Decision, nil)

	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, got)
}
