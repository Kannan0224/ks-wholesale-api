package mailer

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"ks-wholesale-api/internal/models"
)

const (
	defaultOrderQueueSize   = 256
	defaultOrderWorkerCount = 4
	defaultRetryBackoff     = 2 * time.Second
)

// OrderNotifier dispatches Admin order placement emails asynchronously via a bounded worker pool
// so bursts of 30-40+ concurrent orders never block customer checkout responses.
type OrderNotifier struct {
	sender       Sender
	adminEmail   string
	retryBackoff time.Duration
	queue        chan models.Order
	wg           sync.WaitGroup
	mu           sync.Mutex
	closed       bool
}

func NewOrderNotifier(sender Sender, adminEmail string) *OrderNotifier {
	return NewOrderNotifierWithOptions(sender, adminEmail, defaultOrderQueueSize, defaultOrderWorkerCount, defaultRetryBackoff)
}

func NewOrderNotifierWithOptions(sender Sender, adminEmail string, queueSize, workers int, retryBackoff time.Duration) *OrderNotifier {
	if queueSize <= 0 {
		queueSize = defaultOrderQueueSize
	}
	if workers <= 0 {
		workers = defaultOrderWorkerCount
	}
	if retryBackoff < 0 {
		retryBackoff = 0
	}

	n := &OrderNotifier{
		sender:       sender,
		adminEmail:   strings.TrimSpace(adminEmail),
		retryBackoff: retryBackoff,
		queue:        make(chan models.Order, queueSize),
	}

	if sender != nil && n.adminEmail != "" {
		n.wg.Add(workers)
		for i := 0; i < workers; i++ {
			go n.worker()
		}
		log.Printf("[mailer] order notification worker pool started (workers=%d queue=%d)", workers, queueSize)
	}
	return n
}

// NotifyOrderPlaced enqueues an order alert without blocking HTTP checkout handlers.
func (n *OrderNotifier) NotifyOrderPlaced(order models.Order) {
	if n == nil || n.sender == nil || n.adminEmail == "" {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return
	}
	select {
	case n.queue <- order:
	default:
		log.Printf("[mailer] order notification queue full; dropped alert for order=%s", order.OrderNo)
	}
}

// Close closes the queue and waits until pending order emails finish sending or ctx expires.
func (n *OrderNotifier) Close(ctx context.Context) {
	if n == nil || n.sender == nil || n.adminEmail == "" {
		return
	}
	n.mu.Lock()
	if !n.closed {
		n.closed = true
		close(n.queue)
	}
	n.mu.Unlock()

	done := make(chan struct{})
	go func() {
		n.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
		log.Printf("[mailer] shutdown timeout reached before all order notifications finished draining")
	}
}

func (n *OrderNotifier) worker() {
	defer n.wg.Done()
	for order := range n.queue {
		err := n.sender.SendAdminOrderAlert(n.adminEmail, order)
		if err != nil && n.retryBackoff > 0 && IsRetryableError(err) {
			time.Sleep(n.retryBackoff)
			err = n.sender.SendAdminOrderAlert(n.adminEmail, order)
		}
		if err != nil {
			log.Printf("[mailer] failed to send admin alert for order=%s: %v", order.OrderNo, err)
		}
	}
}
