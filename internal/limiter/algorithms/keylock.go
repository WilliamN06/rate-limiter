package algorithms

import (
	"hash/fnv"
	"sync"
)

const keyLockStripes = 256

// keyLock serialises read-modify-write operations on the same key.
// Keys are hashed onto a fixed set of mutexes so memory use stays constant.
type keyLock struct {
	stripes [keyLockStripes]sync.Mutex
}

func (k *keyLock) lock(key string) func() {
	h := fnv.New32a()
	h.Write([]byte(key))
	mu := &k.stripes[h.Sum32()%keyLockStripes]
	mu.Lock()
	return mu.Unlock
}
