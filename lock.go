package discovery

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"hash/fnv"
)

// setLockKey maps a set id to a Postgres advisory-lock key.
func setLockKey(setID string) int64 {
	sum := sha256.Sum256([]byte("discovery:set:" + setID))
	return int64(binary.BigEndian.Uint64(sum[:binary.Size(uint64(0))]))
}

// batesLockKey maps a matter id and Bates prefix to a Postgres advisory-lock key.
func batesLockKey(matterID, prefix string) int64 {
	sum := sha256.Sum256([]byte("discovery:bates:" + matterID + ":" + prefix))
	return int64(binary.BigEndian.Uint64(sum[:binary.Size(uint64(0))]))
}

// withSetProcLock takes a session-scoped Postgres advisory lock for setID, runs fn,
// then releases the lock. retryPass and runProcessing share this so concurrent runs
// serialize per set.
func (s *Server) withSetProcLock(ctx context.Context, setID string, fn func(context.Context) error) error {
	conn, err := s.c.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	key := setLockKey(setID)
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, key); err != nil {
		return err
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, key)
	}()
	return fn(ctx)
}

// hash32 is a stable 32-bit hash for tests and diagnostics.
func hash32(s string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return h.Sum32()
}
