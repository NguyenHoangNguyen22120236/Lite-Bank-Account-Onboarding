package activities

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"go.temporal.io/sdk/temporal"

	onboardingv1 "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
)

type IdentityReader interface {
	GetApplicationIdentity(context.Context, string) (*onboardingv1.IdentityInfo, error)
}

type IdentityVerifier interface {
	VerifyIdentity(context.Context, *onboardingv1.IdentityInfo) (bool, error)
}

type SanctionsScreener interface {
	ScreenSanctions(context.Context, *onboardingv1.IdentityInfo) (bool, error)
}

type StatusUpdater interface {
	UpdateApplicationStatus(context.Context, *onboardingv1.UpdateApplicationStatusRequest) error
}

type ReviewRecorder interface {
	RecordApplicationReview(context.Context, domain.ReviewCommand) (domain.ApplicationReview, error)
}

const VerifyIdentityName = "VerifyIdentityActivity"
const ScreenSanctionsName = "ScreenSanctionsActivity"
const UpdateApplicationStatusName = "UpdateApplicationStatusActivity"
const RecordReviewName = "RecordReviewActivity"

type Activities struct {
	reader   IdentityReader
	verifier IdentityVerifier
	screener SanctionsScreener
	updater  StatusUpdater
	recorder ReviewRecorder
}

func New(reader IdentityReader, verifier IdentityVerifier, screener SanctionsScreener, updater StatusUpdater, recorder ReviewRecorder) *Activities {
	return &Activities{reader: reader, verifier: verifier, screener: screener, updater: updater, recorder: recorder}
}

// Identity never crosses the Activity boundary into workflow history.
func (a *Activities) VerifyIdentityActivity(ctx context.Context, applicationID string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	identity, err := a.reader.GetApplicationIdentity(ctx, applicationID)
	if err != nil {
		return false, activityError(ctx, err)
	}
	if identity == nil {
		return false, temporal.NewNonRetryableApplicationError("identity response missing", "RPCFailedPrecondition", nil)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	verified, err := a.verifier.VerifyIdentity(ctx, identity)
	if err != nil {
		return false, activityError(ctx, err)
	}
	return verified, nil
}

// Identity remains inside the Activity; only the screening result enters history.
func (a *Activities) ScreenSanctionsActivity(ctx context.Context, applicationID string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	identity, err := a.reader.GetApplicationIdentity(ctx, applicationID)
	if err != nil {
		return false, activityError(ctx, err)
	}
	if identity == nil {
		return false, temporal.NewNonRetryableApplicationError("identity response missing", "RPCFailedPrecondition", nil)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	clear, err := a.screener.ScreenSanctions(ctx, identity)
	if err != nil {
		return false, activityError(ctx, err)
	}
	return clear, nil
}

func (a *Activities) UpdateApplicationStatusActivity(ctx context.Context, command *onboardingv1.UpdateApplicationStatusRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.updater.UpdateApplicationStatus(ctx, command); err != nil {
		return activityError(ctx, err)
	}
	return nil
}

func (a *Activities) RecordReviewActivity(ctx context.Context, command domain.ReviewCommand) (domain.ApplicationReview, error) {
	record, err := a.recorder.RecordApplicationReview(ctx, command)
	if err != nil {
		return domain.ApplicationReview{}, activityError(ctx, err)
	}
	if err := domain.ValidateReviewResult(command, record); err != nil {
		return domain.ApplicationReview{}, activityError(ctx, connect.NewError(connect.CodeFailedPrecondition, errors.New("review acknowledgment inconsistent")))
	}
	return record, nil
}
