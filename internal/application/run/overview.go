package run

import "context"

// Overview contains persisted facts only. Loading the console must never trigger
// the expiry transitions performed by List or invent a terminal decision.
type Overview struct {
	Items []ObservationSummary `json:"items"`
	More  bool                 `json:"more"`
}

type ObservationSummary struct {
	ID         string  `json:"id"`
	SceneKey   string  `json:"sceneKey"`
	CreatedAt  int64   `json:"createdAt"`
	DeadlineAt int64   `json:"deadlineAt"`
	Status     string  `json:"status"`
	Result     *string `json:"result,omitempty"`
	Decision   *string `json:"decision,omitempty"`
}

func (s *Service) Overview(ctx context.Context, scope Scope) (Overview, error) {
	if scope.SubmissionCredentialHash != "" {
		return Overview{}, ErrUnauthorized
	}
	return s.repository.Overview(ctx, scope)
}
