package api

import (
	"net/http"
	"time"
)

type credentials struct {
	Name     string `json:"name"`
	Password string `json:"password"`
	Token    string `json:"token,omitempty"`
}

func (s *Server) bootstrap(w http.ResponseWriter, r *http.Request) {
	enrollment := false
	if !s.options.Demo && s.options.EnrollmentToken != "" {
		if err := s.db.Pool.QueryRow(r.Context(), `SELECT NOT EXISTS(SELECT 1 FROM memberships WHERE workspace='default')`).Scan(&enrollment); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	jsonResponse(w, 200, map[string]bool{"demo": s.options.Demo, "enrollment": enrollment})
}
func (s *Server) publicMutation(w http.ResponseWriter, r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin != "" && origin != s.options.Origin {
		problem(w, r, 403, "request origin rejected")
		return false
	}
	return true
}
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.publicMutation(w, r) {
		return
	}
	var input credentials
	if !decode(w, r, &input) {
		return
	}
	token, identity, err := s.auth.Login(r.Context(), input.Name, input.Password, s.options.Demo)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.issue(w, r, token, identity)
}
func (s *Server) demoSession(w http.ResponseWriter, r *http.Request) {
	if !s.options.Demo {
		problem(w, r, 404, "demonstration is disabled")
		return
	}
	if !s.publicMutation(w, r) {
		return
	}
	if !decode(w, r, &struct{}{}) {
		return
	}
	token, identity, err := s.auth.Demo(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.issue(w, r, token, identity)
}
func (s *Server) enroll(w http.ResponseWriter, r *http.Request) {
	if !s.publicMutation(w, r) {
		return
	}
	var input credentials
	if !decode(w, r, &input) {
		return
	}
	if err := s.auth.Enroll(r.Context(), "default", input.Name, input.Password, input.Token, s.options.EnrollmentToken); err != nil {
		s.fail(w, r, err)
		return
	}
	token, identity, err := s.auth.Login(r.Context(), input.Name, input.Password, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.issue(w, r, token, identity)
}
func (s *Server) issue(w http.ResponseWriter, r *http.Request, token string, identity any) {
	if r.Header.Get("X-Chronos-CLI") == "1" && r.Header.Get("Origin") == "" && r.Header.Get("Sec-Fetch-Site") == "" {
		w.Header().Set("X-Chronos-Session", token)
	} else {
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, Secure: s.secure(),
			SameSite: http.SameSiteStrictMode, MaxAge: int((12 * time.Hour).Seconds())})
	}
	jsonResponse(w, 200, identity)
}
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if err := s.auth.Logout(r.Context(), sessionFrom(r).token); err != nil {
		s.fail(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", HttpOnly: true, Secure: s.secure(), SameSite: http.SameSiteStrictMode, MaxAge: -1})
	w.WriteHeader(204)
}
func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	jsonResponse(w, 200, sessionFrom(r).identity)
}
func (s *Server) workspaces(w http.ResponseWriter, r *http.Request) {
	jsonResponse(w, 200, page(sessionFrom(r).identity.Workspaces, ""))
}
func (s *Server) addMember(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name     string `json:"name"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if !decode(w, r, &input) {
		return
	}
	if err := s.auth.AddUser(r.Context(), workspaceFrom(r).ID, actor(r), input.Name, input.Password, input.Role); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(201)
}
