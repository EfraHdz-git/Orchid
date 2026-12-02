package hub

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/EfraHdz-git/owlid/internal/approval"
)

// The two-person rule (phase 6): a request whose rule needs several
// approvers (policy two_person) is approved only when that many different
// people approved it with their passkeys. Each approval is recorded; the one
// that completes the quorum is signed with the others as cosigners, and the
// device verifies every passkey itself against the pinned roster. Paths
// that approve with one gesture (WhatsApp, assistants, the lead agent)
// cannot approve it. Anyone eligible may still deny at once.

const quorumSchema = `CREATE TABLE IF NOT EXISTS request_approvals (request_id TEXT NOT NULL, user_name TEXT NOT NULL, via TEXT NOT NULL,
  evidence TEXT NOT NULL, at INTEGER NOT NULL, PRIMARY KEY (request_id, user_name));`

var quorumMigrations = []string{`ALTER TABLE requests ADD COLUMN cosigners TEXT NOT NULL DEFAULT ''`}

// ErrNeedsQuorum refuses a single-gesture approval of a two-person request.
var ErrNeedsQuorum = errors.New("this request needs two people's approval, each with their passkey on its page")

// quorumOf is how many different approvers a request needs (1 normally).
func quorumOf(r *Request) int {
	var ar approval.Request
	_ = json.Unmarshal(r.Data, &ar)
	return max(ar.Hit.Quorum, 1)
}

// approvalsOf lists the approvals recorded so far, oldest first.
func (s *Store) approvalsOf(ctx context.Context, id string) []Cosign {
	rows, err := s.db.QueryContext(ctx, `SELECT user_name, evidence FROM request_approvals WHERE request_id=? ORDER BY at`, id)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []Cosign
	for rows.Next() {
		var c Cosign
		var ev string
		if rows.Scan(&c.By, &ev) == nil {
			c.Evidence = json.RawMessage(ev)
			out = append(out, c)
		}
	}
	return out
}

func (s *Store) addApproval(ctx context.Context, id, user, via string, evidence []byte) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO request_approvals (request_id,user_name,via,evidence,at) VALUES (?,?,?,?,?)`,
		id, user, via, string(evidence), s.now().Unix())
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return errors.New("you already approved this request; it needs another person")
	}
	return err
}

func (s *Store) setCosigners(ctx context.Context, id string, cs []Cosign) error {
	data, _ := json.Marshal(cs)
	_, err := s.db.ExecContext(ctx, `UPDATE requests SET cosigners=? WHERE id=? AND status='open'`, string(data), id)
	return err
}

func approvedBy(cs []Cosign, name string) bool {
	for _, c := range cs {
		if strings.EqualFold(c.By, name) {
			return true
		}
	}
	return false
}

// approvePart records one passkey approval of a two-person request. It
// reports the earlier approvals as cosigners when this one completes the
// quorum, or done=false while more are needed.
func (s *Server) approvePart(ctx context.Context, req *Request, u *User, evidence []byte) (cosigners []Cosign, done bool, err error) {
	prior := s.store.approvalsOf(ctx, req.ID)
	if approvedBy(prior, u.Name) {
		return nil, false, errors.New("you already approved this request; it needs another person")
	}
	if err := s.store.addApproval(ctx, req.ID, u.Name, ViaPasskey, evidence); err != nil {
		return nil, false, err
	}
	if len(prior)+1 < quorumOf(req) {
		s.log.Info("approval recorded; more needed", "id", req.ID, "by", u.Name, "have", len(prior)+1, "need", quorumOf(req))
		skip := map[string]bool{}
		if users, err := s.store.Users(ctx); err == nil {
			for _, x := range users {
				if x.ID == u.ID || approvedBy(prior, x.Name) {
					skip[x.ID] = true
				}
			}
		}
		go s.notifyPeople(context.WithoutCancel(ctx), req, skip, false) // the others: one more approval needed
		return nil, false, nil
	}
	if err := s.store.setCosigners(ctx, req.ID, prior); err != nil {
		return nil, false, err
	}
	return prior, true, nil
}

// quorumStatus is shown on the request page.
func (s *Server) quorumStatus(ctx context.Context, req *Request) (need int, by []string) {
	need = quorumOf(req)
	if need < 2 {
		return need, nil
	}
	for _, c := range s.store.approvalsOf(ctx, req.ID) {
		by = append(by, c.By)
	}
	return need, by
}
