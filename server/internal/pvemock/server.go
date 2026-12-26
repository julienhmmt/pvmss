// Package pvemock serves a stateful, in-memory imitation of the Proxmox VE REST API.
//
// It lives outside the shipped server: tests start it with httptest and
// cmd/pvemock runs it as a separate process, so PVMSS always talks to it
// through the real Proxmox client. It covers the endpoints PVMSS calls and
// reproduces their status codes and messages. It does not enforce ACLs on
// guests, and it never replaces a check against a real Proxmox.
package pvemock

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	apiPrefix = "/api2/json"

	// TokenID is the API token every mock cluster accepts.
	TokenID = "pvmss@pve!pvmss" //nolint:gosec // public credential of a test server
	// TokenSecret is the secret of TokenID.
	TokenSecret = "pvemock-token-secret" //nolint:gosec // public credential of a test server

	maxRequests = 20_000 // calls kept for Requests

	statusNodeOffline = 595 // Proxmox's "no route to host" for an offline node
)

// Request is one API call received by the mock, for test assertions.
type Request struct {
	Method string
	Path   string // without the /api2/json prefix
	Form   url.Values
}

func (r Request) String() string { return r.Method + " " + r.Path }

type fault struct {
	method, path, message string
	status, times         int
}

// Server is one mock cluster. It is an http.Handler.
type Server struct {
	// TaskDuration is how long asynchronous tasks stay running. Set it before serving.
	TaskDuration time.Duration

	mux *http.ServeMux

	mu         sync.Mutex
	data       Dataset
	destroyed  map[int]destroyedGuest
	tasks      map[string]*task
	running    []*task // oldest first
	taskFault  string
	sessions   map[string]string // ticket -> user
	challenges map[string]string // pending TFA ticket -> user
	consoles   map[string]console
	oidcStates map[string]bool
	requests   []Request
	faults     []*fault
}

// New returns a mock cluster serving data. The server takes ownership of data.
func New(data Dataset) *Server {
	s := &Server{
		mux:        http.NewServeMux(),
		data:       data,
		destroyed:  map[int]destroyedGuest{},
		tasks:      map[string]*task{},
		sessions:   map[string]string{},
		challenges: map[string]string{},
		consoles:   map[string]console{},
		oidcStates: map[string]bool{},
	}

	s.accessRoutes()
	s.clusterRoutes()
	s.guestRoutes()
	s.consoleRoutes()

	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, failf(http.StatusNotImplemented, "Method '%s %s' not implemented", r.Method, r.URL.Path))
	})

	return s
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// Requests returns the calls received so far, oldest first.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.requests)
}

// Config returns a copy of a guest's configuration, nil when it does not exist.
func (s *Server) Config(vmid int) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()

	if g := s.data.Guests[vmid]; g != nil {
		return maps.Clone(g.Config)
	}

	return nil
}

// Change edits the cluster behind PVMSS's back, as an administrator would in Proxmox.
func (s *Server) Change(edit func(*Dataset)) {
	s.mu.Lock()
	defer s.mu.Unlock()

	edit(&s.data)
}

// ForgetRequests empties the list Requests returns.
func (s *Server) ForgetRequests() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.requests = nil
}

// Fail makes the next times calls matching method and path (without the
// /api2/json prefix) answer status with message.
func (s *Server) Fail(method, path string, status int, message string, times int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.faults = append(s.faults, &fault{method: method, path: path, status: status, message: message, times: times})
}

// FailNextTask makes the next task end with message instead of "OK".
func (s *Server) FailNextTask(message string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.taskFault = message
}

// SetLock puts a Proxmox lock ("backup", "migrate", ...) on a guest. An empty lock clears it.
func (s *Server) SetLock(vmid int, lock string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if g := s.data.Guests[vmid]; g != nil {
		g.Lock = lock
	}
}

// apiError is a Proxmox error answer.
type apiError struct {
	status  int
	message string
	fields  map[string]string
}

func (e *apiError) Error() string { return e.message }

func failf(status int, format string, args ...any) error {
	return &apiError{status: status, message: fmt.Sprintf(format, args...)}
}

// dief is the plain 500 a Perl die produces in Proxmox.
func dief(format string, args ...any) error {
	return failf(http.StatusInternalServerError, format, args...)
}

func badParam(field, message string) error {
	return &apiError{status: http.StatusBadRequest, message: "Parameter verification failed.", fields: map[string]string{field: message}}
}

func writeError(w http.ResponseWriter, err error) {
	apiErr, ok := errors.AsType[*apiError](err)
	if !ok {
		apiErr = &apiError{status: http.StatusInternalServerError, message: err.Error()}
	}

	body := map[string]any{"data": nil, "message": apiErr.message + "\n"}
	if apiErr.fields != nil {
		body["errors"] = apiErr.fields
	}

	writeJSON(w, apiErr.status, body)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// call is one authenticated request. user is empty on public routes.
type call struct {
	*http.Request

	user   string
	ticket bool // signed in with a ticket rather than the API token
}

type handler func(c call) (any, error)

// handle registers a route needing authentication. params lists the accepted
// parameters: like Proxmox, the mock refuses the others.
func (s *Server) handle(pattern string, fn handler, params ...string) {
	s.route(pattern, true, fn, params)
}

// public registers a route that needs no authentication.
func (s *Server) public(pattern string, fn handler, params ...string) {
	s.route(pattern, false, fn, params)
}

func (s *Server) route(pattern string, private bool, fn handler, params []string) {
	method, path, _ := strings.Cut(pattern, " ")

	s.mux.HandleFunc(method+" "+apiPrefix+path, func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			writeError(w, failf(http.StatusBadRequest, "%v", err))

			return
		}

		s.mu.Lock()
		defer s.mu.Unlock()

		result, err := s.dispatch(r, private, fn, params)
		if err != nil {
			writeError(w, err)

			return
		}

		writeJSON(w, http.StatusOK, map[string]any{"data": result})
	})
}

func (s *Server) dispatch(r *http.Request, private bool, fn handler, params []string) (any, error) {
	path := strings.TrimPrefix(r.URL.Path, apiPrefix)

	// `make demo` can run for days under PVMSS's polling.
	if len(s.requests) >= maxRequests {
		s.requests = slices.Delete(s.requests, 0, maxRequests/2)
	}

	s.requests = append(s.requests, Request{Method: r.Method, Path: path, Form: r.Form})
	s.settleTasks()

	if err := s.injectedFault(r.Method, path); err != nil {
		return nil, err
	}

	c := call{Request: r}

	if private {
		var err error
		if c.user, c.ticket, err = s.authenticate(r); err != nil {
			return nil, err
		}
	}

	for key := range r.Form {
		if !acceptsParam(params, key) {
			return nil, badParam(key, "property is not defined in schema and the schema does not allow additional properties")
		}
	}

	return fn(c)
}

func (s *Server) injectedFault(method, path string) error {
	for _, f := range s.faults {
		if f.times > 0 && f.method == method && f.path == path {
			f.times--

			return failf(f.status, "%s", f.message)
		}
	}

	return nil
}

// configParams in a parameter list stands for every guest configuration key.
const configParams = "<config>"

var configKey = regexp.MustCompile(`^(name|description|tags|ostype|keyboard|bios|machine|boot|agent|scsihw|sockets|cores|cpu|memory|balloon|numa|onboot|vga|` +
	`ciuser|cipassword|ciupgrade|sshkeys|nameserver|searchdomain|ipconfig\d+|net([12]?\d|3[01])|serial[0-3]|` +
	`scsi([12]?\d|30)|virtio(\d|1[0-5])|sata[0-5]|ide[0-3]|efidisk0|tpmstate0)$`)

func acceptsParam(params []string, key string) bool {
	return slices.Contains(params, key) || (slices.Contains(params, configParams) && configKey.MatchString(key))
}
