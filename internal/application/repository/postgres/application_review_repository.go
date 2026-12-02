package postgres

import (
	"context"
	"errors"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/repository"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/service"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	_ service.ReviewApplicationRepository       = (*ApplicationRepository)(nil)
	_ service.RecordApplicationReviewRepository = (*ApplicationRepository)(nil)
)

func (r *ApplicationRepository) GetReviewByRequestID(ctx context.Context, id uuid.UUID) (domain.ApplicationReview, error) {
	return readReview(ctx, r.database(ctx).QueryRow(ctx, `SELECT `+reviewColumns+` FROM application_reviews WHERE review_request_id=$1`, id))
}

func (r *ApplicationRepository) GetReviewByApplicationID(ctx context.Context, id uuid.UUID) (domain.ApplicationReview, error) {
	return readReview(ctx, r.database(ctx).QueryRow(ctx, `SELECT `+reviewColumns+` FROM application_reviews WHERE application_id=$1`, id))
}

func (r *ApplicationRepository) InsertReview(ctx context.Context, review domain.ApplicationReview) error {
	tx, ok := transactionFromContext(ctx)
	if !ok {
		return transactionRequired()
	}
	_, err := tx.Exec(ctx, `INSERT INTO application_reviews (`+reviewColumns+`) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		review.Command.ApplicationID, review.Command.ReviewRequestID, string(review.Command.Decision), review.Command.Reason,
		review.ReviewedAt, string(review.Result.Status), review.Result.DecisionAccepted)
	var pgerr *pgconn.PgError
	if errors.As(err, &pgerr) && pgerr.Code == "23505" &&
		(pgerr.ConstraintName == "application_reviews_pkey" || pgerr.ConstraintName == "application_reviews_review_request_id_key") {
		return repository.ErrReviewConflict
	}
	if err != nil {
		return databaseError(ctx, "insert application review", err)
	}
	return nil
}

const reviewColumns = `application_id, review_request_id, decision, reason, reviewed_at, result_status, decision_accepted`

func readReview(ctx context.Context, row pgx.Row) (domain.ApplicationReview, error) {
	var review domain.ApplicationReview
	err := row.Scan(&review.Command.ApplicationID, &review.Command.ReviewRequestID, &review.Command.Decision,
		&review.Command.Reason, &review.ReviewedAt, &review.Result.Status, &review.Result.DecisionAccepted)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ApplicationReview{}, repository.ErrReviewNotFound
	}
	if err != nil {
		return domain.ApplicationReview{}, databaseError(ctx, "read application review", err)
	}
	review.Result.ApplicationID = review.Command.ApplicationID
	review.ReviewedAt = review.ReviewedAt.UTC()
	return review, nil
}
