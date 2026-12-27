// bucket.go: bbolt 桶封装：缓存、加载、写回、关闭与刷盘。
package a_boltdb

import (
	"encoding/json"
	"fmt"
	"jiying/middleware/utils"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
)

// 写路径走进程内缓存，后台单 flusher 每 10ms 合并一次 dirty 再 db.Update。
// 崩溃窗口内未 Flush 的写入可能丢失；正常退出/重启必须调用 Flush。
const flushInterval = 10 * time.Millisecond

type Store struct {
	name string
}

type dirtyOp struct {
	del bool
	val []byte
}

type bucketCache struct {
	mu     sync.RWMutex
	loaded bool
	data   map[string][]byte
	dirty  map[string]dirtyOp
}

type persistItem struct {
	bucket string
	key    string
	del    bool
	val    []byte
}

var (
	db     *bolt.DB
	dbOnce sync.Once
	dbErr  error

	cachesMu sync.Mutex
	caches   = map[string]*bucketCache{}

	flushMu        sync.Mutex
	flushCond      = sync.NewCond(&flushMu)
	flushDirty     bool
	flushNow       bool
	writeSeq       uint64
	flushedSeq     uint64
	flushFailedSeq uint64
	flushErr       error
	flusherOnce    sync.Once
	flushKick      = make(chan struct{}, 1)

	// persistFailHook 仅测试注入：返回非 nil 时跳过落盘并视为失败。
	persistFailHook func() error
	persistHookMu   sync.Mutex
)

func setPersistFailHook(fn func() error) {
	persistHookMu.Lock()
	persistFailHook = fn
	persistHookMu.Unlock()
}

func NewBucket(name string, count int32) (*Store, error) {
	dbOnce.Do(func() {
		dir := path.Join(utils.GetDataHome(), "data", "buckets")
		dbPath := path.Join(dir, "middleware.db")
		if err := utils.MkFileDir(dbPath); err != nil {
			dbErr = err
			return
		}
		db, dbErr = bolt.Open(dbPath, 0o600, &bolt.Options{Timeout: 3 * time.Second})
		if dbErr == nil {
			dbErr = db.Update(func(tx *bolt.Tx) error {
				_, err := tx.CreateBucketIfNotExists([]byte("buckets"))
				return err
			})
		}
	})
	if dbErr != nil {
		return nil, dbErr
	}
	err := db.Update(func(tx *bolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists([]byte(name))
		return err
	})
	if err != nil {
		return nil, err
	}
	startFlusher()
	return &Store{name: name}, nil
}

func cloneBytes(v []byte) []byte {
	if v == nil {
		return nil
	}
	out := make([]byte, len(v))
	copy(out, v)
	return out
}

func getCache(name string) *bucketCache {
	cachesMu.Lock()
	c := caches[name]
	if c == nil {
		c = &bucketCache{}
		caches[name] = c
	}
	cachesMu.Unlock()
	return c
}

func (c *bucketCache) ensureLoaded(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loaded {
		return
	}
	c.data = map[string][]byte{}
	c.dirty = map[string]dirtyOp{}
	if db != nil {
		_ = db.View(func(tx *bolt.Tx) error {
			b := tx.Bucket([]byte(name))
			if b == nil {
				return nil
			}
			return b.ForEach(func(k, v []byte) error {
				c.data[string(k)] = cloneBytes(v)
				return nil
			})
		})
	}
	c.loaded = true
}

func (s *Store) cache() *bucketCache {
	c := getCache(s.name)
	c.ensureLoaded(s.name)
	return c
}

func invalidateCache(name string) {
	c := getCache(name)
	c.mu.Lock()
	c.loaded = false
	c.data = nil
	c.dirty = nil
	c.mu.Unlock()
}

func startFlusher() {
	flusherOnce.Do(func() {
		go flushLoop()
	})
}

func markDirty() {
	flushMu.Lock()
	writeSeq++
	flushDirty = true
	flushCond.Broadcast()
	flushMu.Unlock()
}

// Flush 阻塞直到调用时已入队的写全部落盘。db 未打开时为空操作。
func Flush() {
	if db == nil {
		return
	}
	flushMu.Lock()
	target := writeSeq
	flushNow = true
	flushCond.Broadcast()
	flushMu.Unlock()
	kickFlusher()
	flushMu.Lock()
	if flushFailedSeq >= target {
		flushFailedSeq = 0
		flushErr = nil
	}
	for flushedSeq < target {
		flushNow = true
		flushCond.Broadcast()
		flushMu.Unlock()
		kickFlusher()
		flushMu.Lock()
		if flushedSeq >= target {
			break
		}
		flushCond.Wait()
	}
	flushMu.Unlock()
}

// FlushErr 阻塞到调用时写入落盘，并报告仍无法持久化的错误。
func FlushErr() error {
	if db == nil {
		return nil
	}
	flushMu.Lock()
	target := writeSeq
	if flushFailedSeq >= target {
		flushFailedSeq = 0
		flushErr = nil
	}
	flushNow = true
	flushCond.Broadcast()
	flushMu.Unlock()
	kickFlusher()
	flushMu.Lock()
	for flushedSeq < target {
		if flushFailedSeq >= target {
			err := flushErr
			flushMu.Unlock()
			return err
		}
		flushNow = true
		flushCond.Broadcast()
		flushMu.Unlock()
		kickFlusher()
		flushMu.Lock()
		if flushedSeq >= target || flushFailedSeq >= target {
			break
		}
		flushCond.Wait()
	}
	if flushedSeq >= target {
		flushMu.Unlock()
		return nil
	}
	err := flushErr
	flushMu.Unlock()
	return err
}

func kickFlusher() {
	select {
	case flushKick <- struct{}{}:
	default:
	}
}

func stopTimer(timer *time.Timer) {
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
}

func flushLoop() {
	timer := time.NewTimer(time.Hour)
	stopTimer(timer)
	for {
		flushMu.Lock()
		for !flushDirty && !flushNow {
			flushCond.Wait()
		}
		immediate := flushNow
		flushNow = false
		flushMu.Unlock()
		if !immediate {
			timer.Reset(flushInterval)
			select {
			case <-timer.C:
			case <-flushKick:
				stopTimer(timer)
			}
		}
		flushAll()
	}
}

func snapshotDirty() (items []persistItem, snapshotSeq uint64) {
	flushMu.Lock()
	snapshotSeq = writeSeq
	flushMu.Unlock()

	cachesMu.Lock()
	list := make([]*bucketCache, 0, len(caches))
	names := make([]string, 0, len(caches))
	for name, c := range caches {
		list = append(list, c)
		names = append(names, name)
	}
	cachesMu.Unlock()

	for i, c := range list {
		c.mu.Lock()
		for k, op := range c.dirty {
			it := persistItem{bucket: names[i], key: k, del: op.del}
			if !op.del {
				it.val = cloneBytes(op.val)
			}
			items = append(items, it)
		}
		c.dirty = map[string]dirtyOp{}
		c.mu.Unlock()
	}
	return items, snapshotSeq
}

func restoreDirty(items []persistItem) {
	for _, it := range items {
		c := getCache(it.bucket)
		c.mu.Lock()
		if c.dirty == nil {
			c.dirty = map[string]dirtyOp{}
		}
		if _, newer := c.dirty[it.key]; !newer {
			c.dirty[it.key] = dirtyOp{del: it.del, val: it.val}
		}
		c.mu.Unlock()
	}
}

func persistItems(items []persistItem) error {
	persistHookMu.Lock()
	hook := persistFailHook
	persistHookMu.Unlock()
	if hook != nil {
		if err := hook(); err != nil {
			return err
		}
	}
	if db == nil {
		return fmt.Errorf("boltdb not open")
	}
	return db.Update(func(tx *bolt.Tx) error {
		buckets := map[string]*bolt.Bucket{}
		for _, it := range items {
			b := buckets[it.bucket]
			if b == nil {
				var err error
				b, err = tx.CreateBucketIfNotExists([]byte(it.bucket))
				if err != nil {
					return err
				}
				buckets[it.bucket] = b
			}
			if it.del {
				if err := b.Delete([]byte(it.key)); err != nil {
					return err
				}
				continue
			}
			if err := b.Put([]byte(it.key), it.val); err != nil {
				return err
			}
		}
		return nil
	})
}

func flushAll() {
	items, snapshotSeq := snapshotDirty()
	if len(items) == 0 {
		flushMu.Lock()
		if snapshotSeq >= flushFailedSeq {
			flushFailedSeq = 0
			flushErr = nil
		}
		if writeSeq == snapshotSeq {
			flushDirty = false
		}
		if flushedSeq < snapshotSeq {
			flushedSeq = snapshotSeq
		}
		flushCond.Broadcast()
		flushMu.Unlock()
		return
	}
	if err := persistItems(items); err != nil {
		fmt.Fprintf(os.Stderr, "boltdb flush failed: %v\n", err)
		restoreDirty(items)
		flushMu.Lock()
		flushFailedSeq = snapshotSeq
		flushErr = err
		flushDirty = true
		flushCond.Broadcast()
		flushMu.Unlock()
		time.Sleep(flushInterval)
		kickFlusher()
		return
	}
	flushMu.Lock()
	if snapshotSeq >= flushFailedSeq {
		flushFailedSeq = 0
		flushErr = nil
	}
	if flushedSeq < snapshotSeq {
		flushedSeq = snapshotSeq
	}
	if writeSeq == snapshotSeq {
		flushDirty = false
	}
	flushCond.Broadcast()
	flushMu.Unlock()
}

func (s *Store) get(key string, v ...interface{}) []byte {
	c := s.cache()
	k := keyExpand(key, v)
	c.mu.RLock()
	val := c.data[k]
	c.mu.RUnlock()
	return cloneBytes(val)
}

func (s *Store) GetInt(key string, v ...interface{}) int {
	data := s.get(key, v...)
	n := 0
	if err := json.Unmarshal(data, &n); err == nil {
		return n
	}
	if i, err := strconv.Atoi(string(data)); err == nil {
		return i
	}
	return 0
}

func (s *Store) GetInt64(key string, v ...interface{}) int64 {
	data := s.get(key, v...)
	var n int64
	if err := json.Unmarshal(data, &n); err == nil {
		return n
	}
	if i, err := strconv.ParseInt(string(data), 10, 64); err == nil {
		return i
	}
	return 0
}

func (s *Store) GetUint64(key string, v ...interface{}) uint64 {
	data := s.get(key, v...)
	var n uint64
	if err := json.Unmarshal(data, &n); err == nil {
		return n
	}
	if i, err := strconv.ParseUint(string(data), 10, 64); err == nil {
		return i
	}
	return 0
}

func (s *Store) GetString(key string, v ...interface{}) string {
	data := s.get(key, v...)
	var s0 string
	if json.Unmarshal(data, &s0) == nil {
		return s0
	}
	return string(data)
}

func (s *Store) GetBool(key string, v ...interface{}) bool {
	data := s.get(key, v...)
	var b bool
	if json.Unmarshal(data, &b) == nil {
		return b
	}
	return string(data) == "true"
}

func (s *Store) GetBytes(key string, v ...interface{}) []byte {
	return s.get(key, v...)
}

func (s *Store) GetFloat64(key string, v ...interface{}) float64 {
	data := s.get(key, v...)
	var f float64
	if err := json.Unmarshal(data, &f); err == nil {
		return f
	}
	if f64, err := strconv.ParseFloat(string(data), 64); err == nil {
		return f64
	}
	return 0
}

func (s *Store) GetArray(key string, v ...interface{}) []string {
	data := s.get(key, v...)
	arr := []string{}
	if json.Unmarshal(data, &arr) == nil {
		return arr
	}
	if s0 := string(data); s0 != "" {
		if strings.HasPrefix(s0, "[") && strings.HasSuffix(s0, "]") {
			rest := s0[1 : len(s0)-1]
			for _, it := range strings.Split(rest, ",") {
				arr = append(arr, strings.TrimSpace(strings.Trim(it, `"`)))
			}
			return arr
		}
		return []string{s0}
	}
	return arr
}

func (s *Store) Set(key string, v ...interface{}) bool {
	if len(v) != 1 {
		return false
	}
	data, err := json.Marshal(v[0])
	if err != nil {
		data = []byte(fmt.Sprint(v[0]))
	}
	c := s.cache()
	k := anyKey(key)
	copied := cloneBytes(data)
	c.mu.Lock()
	c.data[k] = copied
	c.dirty[k] = dirtyOp{val: cloneBytes(copied)}
	c.mu.Unlock()
	markDirty()
	return true
}

func (s *Store) Push2Array(key string, v ...interface{}) bool {
	k := anyKey(key)
	c := s.cache()
	c.mu.Lock()
	arr := parseArrayLocked(c.data[k])
	if len(v) > 0 {
		switch val := v[0].(type) {
		case string:
			arr = append(arr, val)
		default:
			j, _ := json.Marshal(v[0])
			arr = append(arr, string(j))
		}
	}
	data, _ := json.Marshal(arr)
	c.data[k] = data
	c.dirty[k] = dirtyOp{val: cloneBytes(data)}
	c.mu.Unlock()
	markDirty()
	return true
}

func parseArrayLocked(data []byte) []string {
	arr := []string{}
	if json.Unmarshal(data, &arr) == nil {
		return arr
	}
	if s0 := string(data); s0 != "" {
		if strings.HasPrefix(s0, "[") && strings.HasSuffix(s0, "]") {
			rest := s0[1 : len(s0)-1]
			for _, it := range strings.Split(rest, ",") {
				arr = append(arr, strings.TrimSpace(strings.Trim(it, `"`)))
			}
			return arr
		}
		return []string{s0}
	}
	return arr
}

func (s *Store) Delete(key string, v ...interface{}) {
	k := keyExpand(key, v)
	c := s.cache()
	c.mu.Lock()
	delete(c.data, k)
	c.dirty[k] = dirtyOp{del: true}
	c.mu.Unlock()
	markDirty()
}

func (s *Store) Keys() []string {
	c := s.cache()
	c.mu.RLock()
	keys := make([]string, 0, len(c.data))
	for k := range c.data {
		keys = append(keys, k)
	}
	c.mu.RUnlock()
	sort.Strings(keys)
	return keys
}

func (s *Store) String() string {
	return s.name
}

func anyKey(k string) string { return k }

func keyExpand(base string, v []interface{}) string {
	if len(v) == 0 {
		return anyKey(base)
	}
	parts := make([]string, 0, len(v)+1)
	parts = append(parts, base)
	for _, s := range v {
		parts = append(parts, fmt.Sprint(s))
	}
	return anyKey(strings.Join(parts, ""))
}

func (s *Store) viewRaw(key string) []byte {
	if db == nil {
		return nil
	}
	var data []byte
	_ = db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(s.name))
		if b == nil {
			return nil
		}
		val := b.Get([]byte(key))
		if val != nil {
			data = cloneBytes(val)
		}
		return nil
	})
	return data
}

// MigrateTo 将本桶全部键值复制到 dst（已存在的键跳过），返回复制条数。
func (s *Store) MigrateTo(dst *Store) int {
	if dst == nil || s.name == dst.name {
		return 0
	}
	Flush()
	moved := 0
	_ = db.Update(func(tx *bolt.Tx) error {
		src := tx.Bucket([]byte(s.name))
		if src == nil {
			return nil
		}
		target, err := tx.CreateBucketIfNotExists([]byte(dst.name))
		if err != nil {
			return err
		}
		return src.ForEach(func(k, v []byte) error {
			if target.Get(k) != nil {
				return nil
			}
			if err := target.Put(k, v); err != nil {
				return err
			}
			moved++
			return nil
		})
	})
	invalidateCache(s.name)
	invalidateCache(dst.name)
	return moved
}
