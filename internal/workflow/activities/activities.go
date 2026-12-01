package activities

import (
	"context"

	onboardingv1 "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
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

const VerifyIdentityName = "VerifyIdentityActivity"
const ScreenSanctionsName = "ScreenSanctionsActivity"
const UpdateApplicationStatusName = "UpdateApplicationStatusActivity"

type Activities struct {
	reader   IdentityReader
	verifier IdentityVerifier
	screener SanctionsScreener
	updater  StatusUpdater
}

func New(reader IdentityReader, verifier IdentityVerifier, screener SanctionsScreener, updater StatusUpdater) *Activities {
	return &Activities{reader: reader, verifier: verifier, screener: screener, updater: updater}
}
