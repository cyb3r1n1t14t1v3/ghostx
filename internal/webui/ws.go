package webui

import (
	"net/http"
	"time"

	"github.com/cyb3r1n1t14t1v3/ghostx/internal/daemon"
	"github.com/cyb3r1n1t14t1v3/ghostx/internal/proxyacct"
	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 4096,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

type tickFrame struct {
	Type        string           `json:"type"`
	Status      statusResp       `json:"status"`
	Traffic     trafficRates     `json:"traffic"`
	Connections connectionsFrame `json:"connections"`
}

type trafficRates struct {
	Up   float64 `json:"up"`
	Down float64 `json:"down"`
}

type connectionsFrame struct {
	Live []proxyacct.ConnInfo `json:"live"`
}

type eventFrame struct {
	Type   string     `json:"type"`
	Status statusResp `json:"status"`
	Action string     `json:"action"`
	At     time.Time  `json:"at"`
}

// ws streams a tick frame about once per second plus an event frame whenever
// a session starts or stops.
func (a *apiServer) ws(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	status := a.mgr.Status()
	events := a.mgr.Subscribe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	_ = conn.WriteJSON(tickFrame{
		Type:    "tick",
		Status:  statusResp{Status: status, WebVersion: WebVersion},
		Traffic: a.lastRates(),
		Connections: connectionsFrame{
			Live: liveList(a.mgr.Tracker().Live()),
		},
	})

	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			f := tickFrame{
				Type:    "tick",
				Status:  statusResp{Status: status, WebVersion: WebVersion},
				Traffic: a.lastRates(),
				Connections: connectionsFrame{
					Live: liveList(a.mgr.Tracker().Live()),
				},
			}
			if err := conn.WriteJSON(f); err != nil {
				return
			}
		case <-events:
			status = a.mgr.Status()
			action := "stop"
			if status.State == daemon.StateRunning {
				action = "start"
			}
			if err := conn.WriteJSON(eventFrame{
				Type:   "event",
				Status: statusResp{Status: status, WebVersion: WebVersion},
				Action: action,
				At:     time.Now(),
			}); err != nil {
				return
			}
		}
	}
}

// lastRates reports the per-second rates from the newest history sample,
// avoiding extra calls to Manager.Status (which consumes rate state).
func (a *apiServer) lastRates() trafficRates {
	samples := a.mgr.History().Window(5 * time.Second)
	if len(samples) == 0 {
		return trafficRates{}
	}
	last := samples[len(samples)-1]
	return trafficRates{Up: last.UpRate, Down: last.DownRate}
}

func liveList(live []proxyacct.ConnInfo) []proxyacct.ConnInfo {
	if live == nil {
		return []proxyacct.ConnInfo{}
	}
	return live
}
