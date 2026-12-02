-- +goose Up
CREATE TABLE application_reviews (
    application_id uuid PRIMARY KEY,
    review_request_id uuid NOT NULL UNIQUE,
    decision text NOT NULL,
    reason text,
    reviewed_at timestamptz NOT NULL,
    result_status application_status NOT NULL,
    decision_accepted boolean NOT NULL CHECK (decision_accepted),
    CONSTRAINT application_reviews_application_fk
        FOREIGN KEY (application_id) REFERENCES applications (application_id)
        ON UPDATE NO ACTION ON DELETE NO ACTION,
    CONSTRAINT application_reviews_decision_result_check CHECK (
        (decision = 'HUMAN_REVIEW_DECISION_APPROVED' AND result_status = 'APPLICATION_STATUS_APPROVED') OR
        (decision = 'HUMAN_REVIEW_DECISION_REJECTED' AND result_status = 'APPLICATION_STATUS_REJECTED')
    )
);

-- +goose Down
-- Destructive: only roll back on approved disposable databases.
DROP TABLE application_reviews;
