// Package auth manages local credentials and revocable, hashed sessions.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"

	"chronos/internal/persistence"
	"chronos/internal/persistence/queries"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/argon2"
)

const (
	Administrator   = "administrator"
	Investigator    = "investigator"
	Analyst         = "analyst"
	SessionLifetime = 12 * time.Hour
)

var (
	ErrCredentials = errors.New("invalid credentials")
	ErrEnrollment  = errors.New("enrollment is unavailable")
	ErrValidation  = errors.New("use a 3–48 character lowercase username and a 12–128 byte password")
	ErrBusy        = errors.New("authentication is busy")
	validName      = regexp.MustCompile(`^[a-z][a-z0-9._-]{2,47}$`)
)

type Service struct {
	db        *persistence.Store
	authSlots chan struct{}
	dummy     []byte
}

func New(db *persistence.Store) *Service {
	return &Service{db: db, authSlots: make(chan struct{}, 3), dummy: make([]byte, 48)}
}

type Identity struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	CSRF       string      `json:"csrf"`
	Workspaces []Workspace `json:"workspaces"`
}

type Workspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
	Demo bool   `json:"demo"`
}

func (i Identity) Workspace(id string) (Workspace, bool) {
	for _, workspace := range i.Workspaces {
		if workspace.ID == id {
			return workspace, true
		}
	}
	return Workspace{}, false
}

func RandomToken() string {
	var b [32]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func hashPassword(password string) ([]byte, error) {
	salt := make([]byte, 16, 48)
	_, err := rand.Read(salt)
	if err != nil {
		return nil, err
	}
	return append(salt, argon2.IDKey([]byte(password), salt, 3, 65536, 2, 32)...), nil
}

func matches(encoded []byte, password string) bool {
	if len(encoded) != 48 {
		return false
	}
	got := argon2.IDKey([]byte(password), encoded[:16], 3, 65536, 2, 32)
	return subtle.ConstantTimeCompare(got, encoded[16:]) == 1
}

func (s *Service) acquire(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case s.authSlots <- struct{}{}:
		return nil
	default:
		return ErrBusy
	}
}

func (s *Service) Login(ctx context.Context, name, password string, demo bool) (string, Identity, error) {
	if !validName.MatchString(name) || len(password) > 128 {
		return "", Identity{}, ErrCredentials
	}
	if err := s.acquire(ctx); err != nil {
		return "", Identity{}, err
	}
	defer func() { <-s.authSlots }()
	var id string
	var hash []byte
	err := s.db.Pool.QueryRow(ctx, `SELECT id,password_hash FROM users WHERE name=$1 AND id <> 'chronos-demo'`, name).Scan(&id, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		hash = s.dummy
	} else if err != nil {
		return "", Identity{}, err
	}
	if !matches(hash, password) || id == "" {
		return "", Identity{}, ErrCredentials
	}
	return s.session(ctx, id, demo)
}

func (s *Service) Enroll(ctx context.Context, ws, name, password, provided, expected string) error {
	if expected == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		return ErrEnrollment
	}
	return s.addUser(ctx, ws, "local-enrollment", name, password, Administrator, true)
}

func (s *Service) AddUser(ctx context.Context, ws, actor, name, password, role string) error {
	if role != Administrator && role != Investigator && role != Analyst {
		return ErrValidation
	}
	return s.addUser(ctx, ws, actor, name, password, role, false)
}

func (s *Service) addUser(ctx context.Context, ws, actor, name, password, role string, enroll bool) error {
	if !validName.MatchString(name) || len(password) < 12 || len(password) > 128 {
		return ErrValidation
	}
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer func() { <-s.authSlots }()
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db.Pool, func(tx pgx.Tx) error {
		q := s.db.Q.WithTx(tx)
		if _, err := q.LockWorkspaceRevision(ctx, ws); err != nil {
			return err
		}
		if enroll {
			var present bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM memberships WHERE workspace=$1)`, ws).Scan(&present); err != nil {
				return err
			}
			if present {
				return ErrEnrollment
			}
		}
		id := RandomToken()
		tag, err := tx.Exec(ctx, `INSERT INTO users(id,name,password_hash) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, id, name, hash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return persistence.ErrConflict
		}
		if _, err := tx.Exec(ctx, `INSERT INTO memberships(workspace,user_id,role) VALUES($1,$2,$3)`, ws, id, role); err != nil {
			return err
		}
		return q.AppendAudit(ctx, queries.AppendAuditParams{Workspace: ws, Actor: actor, Action: "member.created", Target: id})
	})
}

func (s *Service) Demo(ctx context.Context) (string, Identity, error) {
	const id = "chronos-demo"
	if err := pgx.BeginFunc(ctx, s.db.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO users(id,name,password_hash) VALUES($1,$1,'') ON CONFLICT (id) DO NOTHING`, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO memberships(workspace,user_id,role) SELECT id,$1,'investigator'
			FROM workspaces WHERE id='demo' AND demo ON CONFLICT DO NOTHING`, id)
		return err
	}); err != nil {
		return "", Identity{}, err
	}
	return s.session(ctx, id, true)
}

func (s *Service) session(ctx context.Context, id string, demo bool) (string, Identity, error) {
	token, csrf := RandomToken(), RandomToken()
	hash := sha256.Sum256([]byte(token))
	if _, err := s.db.Pool.Exec(ctx, `INSERT INTO sessions(token_hash,user_id,csrf,expires_at) VALUES($1,$2,$3,$4)`,
		hash[:], id, csrf, time.Now().Add(SessionLifetime)); err != nil {
		return "", Identity{}, err
	}
	identity, err := s.Identity(ctx, token, demo)
	if err != nil {
		_ = s.Logout(ctx, token)
		return "", Identity{}, err
	}
	return token, identity, nil
}

func (s *Service) Identity(ctx context.Context, token string, demo bool) (Identity, error) {
	if len(token) != 64 {
		return Identity{}, ErrCredentials
	}
	hash := sha256.Sum256([]byte(token))
	rows, err := s.db.Pool.Query(ctx, `SELECT u.id,u.name,s.csrf,w.id,w.name,m.role,w.demo FROM sessions s
		JOIN users u ON u.id=s.user_id JOIN memberships m ON m.user_id=u.id JOIN workspaces w ON w.id=m.workspace
		WHERE s.token_hash=$1 AND s.expires_at>clock_timestamp() AND w.demo=$2 ORDER BY w.id LIMIT 100`, hash[:], demo)
	if err != nil {
		return Identity{}, err
	}
	defer rows.Close()
	var identity Identity
	for rows.Next() {
		var workspace Workspace
		if err := rows.Scan(&identity.ID, &identity.Name, &identity.CSRF, &workspace.ID, &workspace.Name, &workspace.Role, &workspace.Demo); err != nil {
			return Identity{}, err
		}
		identity.Workspaces = append(identity.Workspaces, workspace)
	}
	if err := rows.Err(); err != nil {
		return Identity{}, err
	}
	if len(identity.Workspaces) == 0 {
		return Identity{}, ErrCredentials
	}
	return identity, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	hash := sha256.Sum256([]byte(token))
	_, err := s.db.Pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash=$1 OR expires_at<clock_timestamp()`, hash[:])
	return err
}

func ValidWorkspace(s string) bool {
	return validName.MatchString(s) && !strings.ContainsAny(s, "._")
}
