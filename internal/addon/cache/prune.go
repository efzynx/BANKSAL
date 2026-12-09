package cache

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Prune membatasi total ukuran cache ke CACHE_MAX_MB dengan menghapus track
// paling lama dipakai (§8.5).
//
// Tiga hal yang harus benar dan mudah salah:
//   - hanya file .audio yang dihitung; .blocks.json bukan track, dan
//     menghapusnya sementara audionya bertahan membuat file yang tidak bisa
//     dipercaya lagi;
//   - ukuran dihitung dari blok yang benar-benar dialokasikan, karena file
//     dibuat sepanjang total dan tetap sparse — stat.Size() akan melaporkan
//     puluhan MB untuk track yang baru beberapa MB;
//   - job yang punya pembaca aktif tidak pernah dihapus. Melepas file di tengah
//     pembacaan adalah cara satu track mati sampai proses restart.
func (m *Manager) Prune() {
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return
	}

	m.mu.Lock()
	jobs := make(map[string]*Job, len(m.jobs))
	for id, j := range m.jobs {
		jobs[id] = j
	}
	m.mu.Unlock()

	type candidate struct {
		id    string
		audio string
		meta  string
		size  int64
		at    time.Time
		job   *Job
	}

	cands := make([]candidate, 0, len(entries))
	var total int64
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), audioSuffix) {
			continue
		}
		id := strings.TrimSuffix(e.Name(), audioSuffix)
		info, err := e.Info()
		if err != nil {
			continue
		}
		c := candidate{
			id:    id,
			audio: filepath.Join(m.dir, e.Name()),
			meta:  m.metaPath(id),
			size:  allocatedSize(info),
			at:    info.ModTime(),
			job:   jobs[id],
		}
		if c.job != nil {
			c.at = c.job.lastUsedAt()
		}
		total += c.size
		cands = append(cands, c)
	}
	if total <= m.cacheMax {
		return
	}

	sort.Slice(cands, func(a, b int) bool { return cands[a].at.Before(cands[b].at) })
	for _, c := range cands {
		if total <= m.cacheMax {
			break
		}
		if c.job != nil && !c.job.idleForEviction() {
			continue
		}
		if err := os.Remove(c.audio); err != nil && !errors.Is(err, os.ErrNotExist) {
			continue
		}
		_ = os.Remove(c.meta)
		total -= c.size
		if c.job != nil {
			m.drop(c.id, c.job)
		}
	}
}

// allocatedSize mengembalikan byte yang benar-benar terpakai di disk; file
// sparse dilaporkan sebesar blok yang dialokasikan, bukan panjang logisnya.
func allocatedSize(info os.FileInfo) int64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		if st.Blocks > 0 {
			return st.Blocks * 512
		}
	}
	return info.Size()
}
