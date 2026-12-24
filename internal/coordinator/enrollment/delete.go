package enrollment

import (
	"context"
	"errors"
)

// ErrBrokerLoginNotRestored marks a delete that failed after the node's broker
// login was removed and could not be put back.
var ErrBrokerLoginNotRestored = errors.New("enrollment: broker login not restored")

// DeletePrincipal deletes an account. When it is the account of a node's latest
// enrollment, that node's built-in broker login is removed too, or neither is.
func (s *Service) DeletePrincipal(ctx context.Context, principalID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var undos []func() error
	undo := func(cause error) error {
		for i := len(undos) - 1; i >= 0; i-- {
			if err := undos[i](); err != nil {
				return errors.Join(ErrBrokerLoginNotRestored, cause, err)
			}
		}
		return cause
	}
	if s.cfg.BrokerMode == BrokerModeBuiltin {
		nodeIDs, err := s.nodesEnrolledAs(ctx, principalID)
		if err != nil {
			return err
		}
		for _, nodeID := range nodeIDs {
			restore, err := s.broker.Remove(nodeID)
			if err != nil {
				return undo(err)
			}
			undos = append(undos, restore)
		}
	}
	if err := s.ids.DeletePrincipal(ctx, principalID); err != nil {
		return undo(err)
	}
	return nil
}

// nodesEnrolledAs lists the nodes whose latest redeemed enrollment uses
// principalID.
func (s *Service) nodesEnrolledAs(ctx context.Context, principalID string) ([]string, error) {
	codes, err := s.st.ListNodeEnrollmentCodes(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	for _, code := range codes {
		if code.RedeemedAt == nil || code.PrincipalID != principalID || seen[code.NodeID] {
			continue
		}
		seen[code.NodeID] = true
		latest, found, err := s.st.LatestRedeemedNodeEnrollment(ctx, code.NodeID)
		if err != nil {
			return nil, err
		}
		if found && latest.PrincipalID == principalID {
			out = append(out, code.NodeID)
		}
	}
	return out, nil
}
