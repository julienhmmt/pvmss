package notify

import (
	"context"
	"errors"
	"log/slog"
	"pvmss/server/internal/store"
	"pvmss/server/internal/telemetry"
	"time"
)

const (
	pollInterval = 15 * time.Second
	// outageGrace keeps a short cut, or a restart, from raising an alert.
	outageGrace = 2 * time.Minute
	retention   = 30 * 24 * time.Hour
)

// retryDelays are the waits after each failed attempt; the last failure is final.
var retryDelays = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}

// WebhookSender makes one delivery attempt. *Sender satisfies it.
type WebhookSender interface {
	Send(ctx context.Context, target store.WebhookTarget, d store.Delivery) error
}

// Dispatcher delivers the queue in the background and watches the clusters.
type Dispatcher struct {
	Store  *store.Store
	Sender WebhookSender
	Log    *slog.Logger
	Now    func() time.Time
	// Clusters lists the active clusters; Fresh tells whether one answers.
	Clusters func() []string
	Fresh    func(name string) bool
}

// Run works until ctx ends. A request already sent is allowed to finish.
func (d Dispatcher) Run(ctx context.Context) {
	if err := d.Store.FailInterruptedDeliveries(ctx); err != nil {
		d.logStoreError(ctx, err)
	}

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	var down map[string]time.Time

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			down = d.watchClusters(ctx, down)
			d.deliverDue(ctx)

			if err := d.Store.PruneDeliveries(ctx, d.Now().Add(-retention)); err != nil {
				d.logStoreError(ctx, err)
			}
		}
	}
}

// watchClusters reports the clusters that stay unreachable past outageGrace.
// It returns when each unreachable cluster was first seen down.
func (d Dispatcher) watchClusters(ctx context.Context, before map[string]time.Time) map[string]time.Time {
	down := make(map[string]time.Time)
	names := make([]string, 0, len(before))
	now := d.Now()

	for _, name := range d.Clusters() {
		if d.Fresh(name) {
			continue
		}

		since, known := before[name]
		if !known {
			since = now
		}

		down[name] = since
		names = append(names, name)

		if now.Sub(since) < outageGrace {
			continue
		}

		if err := d.Store.OpenClusterIncident(ctx, name, since); err != nil {
			d.logStoreError(ctx, err)
		}
	}

	if err := d.Store.CloseClusterIncidents(ctx, names); err != nil {
		d.logStoreError(ctx, err)
	}

	return down
}

func (d Dispatcher) deliverDue(ctx context.Context) {
	for ctx.Err() == nil {
		delivery, ok, err := d.Store.ClaimDelivery(ctx, d.Now())
		if err != nil {
			d.logStoreError(ctx, err)

			return
		}

		if !ok {
			return
		}

		// Stopping PVMSS must not cut a request the receiver may have read.
		d.deliver(context.WithoutCancel(ctx), delivery)
	}
}

func (d Dispatcher) deliver(ctx context.Context, delivery store.Delivery) {
	log := d.Log.With("component", "notify", "notification", delivery.Event, "deliveryId", delivery.EventID, "attempt", delivery.Attempts)

	target, err := d.Store.WebhookTarget(ctx)
	if err != nil {
		log.ErrorContext(ctx, "webhook settings unreadable", "event", "notification_failed", "error", err)

		if err := d.Store.FinishDelivery(ctx, delivery.ID, "invalid_config"); err != nil {
			d.logStoreError(ctx, err)
		}

		return
	}

	failure := asSendError(d.Sender.Send(ctx, target, delivery))
	if failure == nil {
		telemetry.RecordNotification(ctx, delivery.Event, "success")
		log.DebugContext(ctx, "notification sent", "event", "notification_sent")

		if err := d.Store.FinishDelivery(ctx, delivery.ID, ""); err != nil {
			d.logStoreError(ctx, err)
		}

		return
	}

	telemetry.RecordNotification(ctx, delivery.Event, "failure")

	if failure.Retry && delivery.Attempts <= len(retryDelays) {
		log.WarnContext(ctx, "notification not delivered, will retry", "event", "notification_retry", "reason", failure.Code)

		if err := d.Store.RetryDelivery(ctx, delivery.ID, failure.Code, d.Now().Add(retryDelays[delivery.Attempts-1])); err != nil {
			d.logStoreError(ctx, err)
		}

		return
	}

	log.ErrorContext(ctx, "notification given up", "event", "notification_failed", "reason", failure.Code)

	if err := d.Store.FinishDelivery(ctx, delivery.ID, failure.Code); err != nil {
		d.logStoreError(ctx, err)
	}
}

func asSendError(err error) *SendError {
	if err == nil {
		return nil
	}

	if failure, ok := errors.AsType[*SendError](err); ok {
		return failure
	}

	return &SendError{Code: "connection_failed", Retry: true}
}

func (d Dispatcher) logStoreError(ctx context.Context, err error) {
	if ctx.Err() != nil {
		return
	}

	d.Log.ErrorContext(ctx, "notification queue error", "component", "notify", "event", "notification_queue_failed", "error", err)
}
