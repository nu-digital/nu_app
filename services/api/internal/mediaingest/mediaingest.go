// Package mediaingest は、サーバー側で取得した画像（商品画像など）を、既存の画像処理（形式・構造の検査→縮小・再エンコード）を通して保存する。
// APIのアップロード（POST /media）と同じ検査・同じ保存先。呼び出し側は、取得元の安全性（SSRF対策）を先に確保すること（safefetch）。
package mediaingest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nu-digital/nu_app/services/api/internal/media"
	"github.com/nu-digital/nu_app/services/api/internal/store"
)

// Ingest は画像のバイト列を検査・処理して保存し、media_assets の行を返す。失敗したら（DBに書けなければ）ファイルも消す。
func Ingest(ctx context.Context, q *store.Queries, ms *media.Store, data []byte, purpose media.Purpose, uploadedBy pgtype.UUID) (store.MediaAsset, error) {
	info, err := media.Scan(data)
	if err != nil {
		return store.MediaAsset{}, err
	}
	res, err := media.Process(data, info, purpose)
	if err != nil {
		return store.MediaAsset{}, err
	}
	id, err := q.NewUUID(ctx)
	if err != nil {
		return store.MediaAsset{}, err
	}
	key, err := media.NewKey(id.String(), res.Ext)
	if err != nil {
		return store.MediaAsset{}, err
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return store.MediaAsset{}, err
	}
	pid := base64.RawURLEncoding.EncodeToString(b[:])
	if err := ms.Put(key, res.Data); err != nil {
		return store.MediaAsset{}, err
	}
	sum := sha256.Sum256(res.Data)
	a, err := q.InsertMediaAsset(ctx, store.InsertMediaAssetParams{ID: id, PublicID: pid, StorageKey: key, MimeType: res.Mime, ByteSize: int64(len(res.Data)),
		Width: int32(res.W), Height: int32(res.H), Sha256: hex.EncodeToString(sum[:]), Purpose: string(purpose), UploadedBy: uploadedBy})
	if err != nil {
		_ = ms.Remove(key)
		return store.MediaAsset{}, err
	}
	return a, nil
}
