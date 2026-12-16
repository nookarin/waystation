package board

import (
	"context"
	"net/http"
	"time"

	"github.com/nookarin/waystation/internal/accounts"
)

// "Try the demo" (REF-4, REF-8). One click opens a throwaway guest session with
// no account. It is off unless the operator turns it on, and a guest is held to
// a short list of routes (see authGuest) and a tiny Lockers area.
const (
	demoSessionTTL    = 2 * time.Hour // a guest and its files are deleted after this
	demoMaxGuests     = 25            // live guests at once
	demoStartsPerHour = 5             // new guest sessions per client address

	guestMaxFile    = 2 << 20 // largest single file a guest may upload
	guestMaxBytes   = 10 << 20
	guestMaxEntries = 100 // files plus folders
)

func (b *Board) handleDemo(w http.ResponseWriter, r *http.Request) {
	if need, err := b.cfg.Accounts.NeedsSetup(r.Context()); err != nil {
		b.accountErr(w, err)
		return
	} else if need {
		writeErr(w, http.StatusForbidden, "the demo is not available yet")
		return
	}
	ip := b.clientAddr(r).String()
	if !b.guestLimiter.Allow(ip) {
		writeErr(w, http.StatusTooManyRequests, accounts.ErrRateLimited.Error())
		return
	}
	b.purgeGuests(r.Context()) // free places taken by guests that have expired
	u, tok, sess, err := b.cfg.Accounts.CreateGuest(r.Context(), demoSessionTTL, demoMaxGuests)
	if err != nil {
		if err == accounts.ErrGuestsFull {
			writeErr(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		b.accountErr(w, err)
		return
	}
	b.setCookie(w, r, tok, sess.ExpiresAt)
	b.log.Info("demo guest started", "guest", u.Username, "client", ip)
	writeJSON(w, http.StatusCreated, map[string]any{"user": u, "csrf": sess.CSRF})
}

// purgeGuests deletes expired guests and their files.
func (b *Board) purgeGuests(ctx context.Context) {
	ids, err := b.cfg.Accounts.PurgeGuests(ctx)
	if err != nil {
		b.log.Warn("demo: purge guests", "err", err)
		return
	}
	for _, id := range ids {
		if b.cfg.Lockers != nil {
			// A background rescan may still hold the folder open for a moment
			// (Windows refuses to delete it then), so try a few times.
			var err error
			for try := 0; try < 5; try++ {
				if err = b.cfg.Lockers.RemoveUser(id); err == nil {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if err != nil {
				b.log.Warn("demo: remove guest files", "err", err)
			}
		}
		if b.lk != nil {
			b.lk.mu.Lock()
			delete(b.lk.tus, id)
			delete(b.lk.pending, id)
			b.lk.mu.Unlock()
		}
		b.dav.forget(id)
		b.log.Info("demo guest removed", "id", id)
	}
}

func (b *Board) runGuestPurge(ctx context.Context) {
	b.purgeGuests(ctx)
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			b.purgeGuests(ctx)
		}
	}
}

// guestRoom enforces a guest's Lockers limits before a write. For an upload it
// returns the most bytes the file may have (the smaller of the per-file cap and
// the space left); for creating a folder it only checks the entry count. The
// caller holds guestMu. It writes the error response itself.
func (b *Board) guestRoom(w http.ResponseWriter, r *http.Request, a *authCtx, upload bool) (int64, bool) {
	// Count what is on disk now; a stale figure would let a guest overshoot.
	u, err := b.cfg.Lockers.Scan(r.Context(), a.User.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "storage error")
		return 0, false
	}
	if u.Files+u.Folders >= guestMaxEntries {
		writeErr(w, http.StatusRequestEntityTooLarge, "the demo storage is full: too many files and folders")
		return 0, false
	}
	left := guestMaxBytes - u.Bytes
	if upload && left <= 0 {
		writeErr(w, http.StatusRequestEntityTooLarge, "the demo storage is full")
		return 0, false
	}
	limit := int64(guestMaxFile)
	if left < limit {
		limit = left
	}
	return limit, true
}
