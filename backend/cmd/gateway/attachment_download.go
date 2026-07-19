package main

import (
	"errors"
	"io"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/storage"
)

// handleAttachmentDownload streams a customer-complaint attachment back to the
// dashboard. The dashboard cannot reach MinIO directly, so the gateway proxies
// the bytes.
//
// Authorisation: the s3:// URI must actually appear in some
// channel_touches.attachments row. That guard is what stops an authenticated
// staffer from enumerating arbitrary MinIO keys (Annexure-A PDFs, staging
// blobs) — only URIs that are genuine, persisted complaint attachments resolve.
//
// Content-Type + filename come from the same JSONB metadata so the browser
// renders images/PDFs inline and names downloads correctly.
func handleAttachmentDownload(pool *pgxpool.Pool, store *storage.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if auth.FromContext(ctx) == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		if store == nil {
			httpx.WriteError(w, http.StatusServiceUnavailable, "storage_unavailable", "")
			return
		}

		uri := r.URL.Query().Get("uri")
		if uri == "" {
			httpx.WriteError(w, http.StatusBadRequest, "missing_uri", "")
			return
		}

		// Gate: the URI must be a real, persisted complaint attachment. Also
		// pull the metadata we need for the response headers in the same trip.
		var filename, contentType *string
		err := pool.QueryRow(ctx, `
			SELECT a->>'filename', a->>'content_type'
			  FROM channel_touches ct, jsonb_array_elements(ct.attachments) a
			 WHERE a->>'uri' = $1
			 LIMIT 1`, uri).Scan(&filename, &contentType)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				httpx.WriteError(w, http.StatusNotFound, "not_found", "")
				return
			}
			log.FromContext(ctx).Error().Err(err).Msg("attachment lookup")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		bucket, key, err := storage.ParseObjectURI(uri)
		if err != nil || bucket != store.Bucket() {
			// Metadata referenced a URI we can't serve (wrong bucket / malformed).
			httpx.WriteError(w, http.StatusNotFound, "not_found", "")
			return
		}

		obj, err := store.Get(ctx, key)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Str("key", key).Msg("attachment fetch")
			httpx.WriteError(w, http.StatusBadGateway, "storage_read_failed", "")
			return
		}
		defer obj.Close()

		ct := "application/octet-stream"
		if contentType != nil && *contentType != "" {
			ct = *contentType
		}
		w.Header().Set("Content-Type", ct)
		// inline so the browser previews images/PDFs; the frontend renders
		// images in-thread and offers a download link for everything else.
		disp := "inline"
		if filename != nil && *filename != "" {
			disp += `; filename="` + sanitiseUploadFilename(*filename) + `"`
		}
		w.Header().Set("Content-Disposition", disp)
		w.WriteHeader(http.StatusOK)
		if _, err := io.Copy(w, obj); err != nil {
			log.FromContext(ctx).Warn().Err(err).Str("key", key).Msg("attachment stream aborted")
		}
	}
}
