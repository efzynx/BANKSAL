package library

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
)

// Library menghubungkan katalog SQLite dengan tempat byte audio disimpan.
// Handler addon hanya berbicara dengan tipe ini, supaya perbedaan disk-lokal
// vs R2 tidak bocor ke jalur HTTP.
type Library struct {
	db *sql.DB
	st storage.Store
}

// New merakit Library. st boleh nil untuk pemakaian baca-katalog saja (mis.
// test pencarian tanpa storage).
func New(db *sql.DB, st storage.Store) *Library {
	return &Library{db: db, st: st}
}

// Search menjalankan pencarian FTS5 dan mengembalikan paling banyak limit hasil.
func (l *Library) Search(q string, limit int) ([]store.Track, error) {
	return store.SearchTracks(l.db, q, limit)
}

// Get mengambil satu track GLOBAL lewat id (dipakai antarmuka Addon eksternal
// agar koleksi Vault Pribadi tidak pernah bocor lewat key addon).
func (l *Library) Get(id string) (*store.Track, error) {
	return store.GetGlobalTrack(l.db, id)
}

// Cover mengambil byte sampul berdasarkan hash sha256.
func (l *Library) Cover(hash string) (*store.Cover, error) {
	return store.GetCover(l.db, hash)
}

// Count melaporkan jumlah track di katalog.
func (l *Library) Count() (int, error) { return store.CountTracks(l.db) }

// Storage mengembalikan tempat byte audio, atau nil bila belum dirakit.
func (l *Library) Storage() storage.Store { return l.st }

// Presign meminta URL langsung dari storage. ok=false berarti pemanggil harus
// memproksi byte-nya sendiri lewat /media (disk lokal).
func (l *Library) Presign(ctx context.Context, key string, ttl time.Duration) (string, bool, error) {
	if l.st == nil {
		return "", false, errors.New("library: storage belum dirakit")
	}
	return l.st.Presign(ctx, key, ttl)
}
