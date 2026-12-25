package pvemock

import (
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// task is one Proxmox worker. done runs when it succeeds, undo when it fails.
type task struct {
	upid, node, kind, id, user string
	started, due               time.Time
	exit                       string // empty while running
	failure                    string
	done, undo                 func()
}

// startTask registers a worker and returns its UPID. A non-empty failure is its error message.
func (s *Server) startTask(c call, node, kind string, vmid int, failure string, done, undo func()) string {
	if failure == "" {
		failure, s.taskFault = s.taskFault, ""
	}

	now := time.Now()
	t := &task{
		node: node, kind: kind, id: strconv.Itoa(vmid), user: c.user, failure: failure,
		started: now, due: now.Add(s.TaskDuration), done: done, undo: undo,
	}
	t.upid = fmt.Sprintf("UPID:%s:%08X:%08X:%08X:%s:%s:%s:", node, 0x1000+len(s.tasks), len(s.tasks), now.Unix(), kind, t.id, t.user)
	s.tasks[t.upid] = t
	s.taskOrder = append(s.taskOrder, t)

	return t.upid
}

// settleTasks ends the workers whose time is up. Every API call runs it first.
func (s *Server) settleTasks() {
	now := time.Now()

	for _, t := range s.taskOrder {
		if t.exit != "" || t.due.After(now) {
			continue
		}

		t.exit = "OK"

		effect := t.done
		if t.failure != "" {
			t.exit, effect = t.failure, t.undo
		}

		if effect != nil {
			effect()
		}
	}
}

func (s *Server) task(c call) (*task, error) {
	t := s.tasks[c.PathValue("upid")]
	if t == nil || t.node != c.PathValue("node") {
		return nil, badParam("upid", "unable to parse worker upid '"+c.PathValue("upid")+"'")
	}

	return t, nil
}

func (s *Server) taskStatus(c call) (any, error) {
	t, err := s.task(c)
	if err != nil {
		return nil, err
	}

	row := map[string]any{
		"upid": t.upid, "node": t.node, "type": t.kind, "id": t.id, "user": t.user,
		"starttime": t.started.Unix(), "status": statusRunning,
	}
	if t.exit != "" {
		row["status"], row["exitstatus"] = statusStopped, t.exit
	}

	return row, nil
}

func (s *Server) taskLog(c call) (any, error) {
	t, err := s.task(c)
	if err != nil {
		return nil, err
	}

	lines := []string{"starting " + t.kind + " for VM " + t.id}

	switch {
	case t.failure != "" && t.exit != "":
		lines = append(lines, "TASK ERROR: "+t.exit)
	case t.exit != "":
		lines = append(lines, "TASK OK")
	}

	rows := make([]map[string]any, len(lines))
	for i, line := range lines {
		rows[i] = map[string]any{"n": i + 1, "t": line}
	}

	return rows, nil
}

func flag(on bool) int {
	if on {
		return 1
	}

	return 0
}

// onlineNode returns the node of the request path, or the error Proxmox's proxy gives.
func (s *Server) onlineNode(c call) (*Node, error) {
	name := c.PathValue("node")
	for i := range s.data.Nodes {
		if s.data.Nodes[i].Name != name {
			continue
		}

		if s.data.Nodes[i].Offline {
			return nil, failf(statusNodeOffline, "No route to host")
		}

		return &s.data.Nodes[i], nil
	}

	return nil, failf(http.StatusInternalServerError, "hostname lookup '%s' failed - failed to get address info for: %s: Name or service not known", name, name)
}
