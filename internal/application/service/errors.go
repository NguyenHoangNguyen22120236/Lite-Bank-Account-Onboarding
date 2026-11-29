package service

import "errors"

var (
	ErrInvalidRequestID     = errors.New("request_id must be a non-nil UUID")
	ErrInvalidApplicationID = errors.New("application_id must be a non-nil UUID")
	ErrInvalidTermID        = errors.New("term_id must be nonblank and contain no NUL characters")
)

var (
	ErrWorkflowClosed            = errors.New("workflow ended unsuccessfully; operational recovery required")
	ErrWorkflowStateInconsistent = errors.New("workflow and application state are inconsistent")
	ErrWorkflowUnavailable       = errors.New("workflow startup unavailable; retry StartApplication with the same request_id")
	ErrWorkflowStartup           = errors.New("could not establish workflow startup")
)

var (
	ErrTermsSignalUnavailable    = errors.New("terms signal unavailable; acceptance may be committed; retry AcceptTerms with the same application_id and term_id")
	ErrTermsSignalReconciliation = errors.New("terms signal target missing or closed; acceptance may be committed; workflow reconciliation required")
	ErrTermsSignalDelivery       = errors.New("could not deliver terms signal; acceptance may be committed")
)
