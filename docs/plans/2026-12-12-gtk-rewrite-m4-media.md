# GTK Rewrite — Milestone 4: Media — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Media messages work end to end on the real backend and the fake: images, stickers (animated WebP included), videos, GIFs (`gifPlayback` videos), audio and voice notes with a player, documents (icon, name, size, open, save); downloads with progress, "Save as", direct download to the Downloads folder with a toast; a full-window lightbox (Esc, arrows, zoom); sending attachments from a file chooser, pasted images and drag-and-drop, with captions; thumbnails; size-capped media and thumbnail caches.

**Architecture:** Everything is added through the contracts from `docs/plans/2026-12-12-gtk-rewrite-m3-6-contracts.md` (C1–C3), no shared file is edited. Backend: `*backend.Backend` implements `model.MediaService` in new `media_*.go`, `thumbs_*.go`, `upload_*.go` files, attaches `model.Message.Media` with an enricher (`registerEnricher("media", …)`), streams downloads to disk through whatsmeow's `DownloadMediaWithPathToFile` (reached by an optional-interface assertion on `waAdapter`, so `client.go` is untouched) and publishes `EventMediaProgress`. Non-image files live content-addressed at `<cache>/media/<hex(FileSHA256)><ext>` (the hash is already stored in `message_media`, so no index table is needed); images stay in the store's `image_index`. UI: one `SlotContent` bubble part per media kind (`registerBubblePart`), a shared off-main-thread decoder (pure Go → `GdkMemoryTexture`) with a byte-capped texture LRU, a download coordinator fed by `EventMediaProgress` (`registerEventHandler` → `Host.UpdateMessage`), GStreamer playback through `GtkMediaFile`/`GtkVideo` (GTK 4.14 APIs only), the lightbox as a `Host.ShowPage` full page, and the attach button / preview bar as composer accessories.

**Tech Stack:** as M1/M2/C (Go 1.26.5, gotk4 v0.3.1 / GTK ≥ 4.14, whatsmeow, sqlite). `golang.org/x/image` (already a dependency: `webp`, plus `draw` for scaling). GStreamer via GTK's media backend (runtime only).

**Spec:** `docs/specs/2026-12-11-gtk-rewrite-design.md` (approved; M4 row of the feature inventory). Controller brief: `.superpowers/sdd/m3-6-parallel-brief.md`. Contracts: `docs/plans/2026-12-12-gtk-rewrite-m3-6-contracts.md` (types `model.Media`, `model.MediaState`, `model.Attachment`, `model.MediaService`, `model.MediaGallery`; registries and `Host` in `internal/ui/gtk`). Deferred to M4 by earlier ledgers: media/thumbs cache eviction (M1 T6), download toast producer (M1 T7). React reference: `git show 6709253:frontend/src/components/chat/MediaContent.tsx`, `components/Lightbox.tsx`, `components/chat/MessageItem.tsx` (document card, `formatSize`, `handleImageDownload`), `components/chat/ChatInput.tsx` (attach menu, `FilePreview`, `ImagePreview`), `screens/ChatDetail.tsx` (`handleSendMessage`, paste, file select), `api/media.go` (`DownloadImageToFile`: saves to `~/Downloads`, "Save as" only on a name clash, "Downloaded: <path>").

## Global Constraints

- All M1/M2/C Global Constraints apply: one module; gotk4 v0.3.1, GTK ≥ 4.14 (our cgo and CSS ≤ 4.14; GTK APIs used here: `GtkFileDialog` 4.10, `GtkFileLauncher` 4.10, `GtkMediaFile`/`GtkVideo`/`GtkMediaStream` 4.0, `GdkTextureDownloader` 4.10, `GdkMemoryTexture` 4.0, `GtkDropTarget` + `GdkFileList` 4.6, `GtkGestureZoom` 4.0, `GtkPicture.set_content_fit` 4.8 — nothing newer); no Wails/WebKit/HTML/base64; GTK calls on the main thread only; backend I/O never on the main thread; UI and fake never import `internal/backend` or whatsmeow; conventional commits, no AI attribution; the real binary may be run only to reach the QR page.
- **No shared file is edited.** Shared after C: `internal/model/*`, `internal/view/{rows,richtext,text}.go`, `internal/backend/{enrich,messages,handler,capabilities,client,backend,session}.go`, `internal/fake/{fake,scenarios}.go`, `internal/ui/gtk/{app,bubble,chatview,chatctl,composer,sidebar,chatmenu,context,host,registry,bubbleparts,msgactions,headerslots,composerslots,sidepanel,pages,sidebartabs,eventhooks,prefs}.go`, `css/extensions.css`, `cmd/*`. A task that needs a contract change stops and reports **NEEDS_CONTEXT** to the controller.
- **No schema change** (`internal/store/schema.go` untouched). Data the schema does not keep (`FileLength`, `Seconds`, `PTT`, waveform) is derived or left unknown exactly as the C1 godoc of `model.Media` allows (decision D4).
- **Lightweight:** no image is decoded on the main thread (decode, EXIF orientation, scaling and WebP animation compositing run in worker goroutines; the main thread only wraps finished pixel buffers in `GdkMemoryTexture`); decoded textures live in a byte-capped LRU; at most one `GtkMediaFile` per playing item, released on row unbind/unmap; GIFs and animated stickers stop after 3 loops (React `MAX_GIF_LOOPS = 3`; ruling below) so idle CPU returns to ~0; no per-frame callback stays installed while nothing animates.
- **Hostile input:** file names from messages, documents, clipboard data and dropped files are untrusted: sanitise names (no path separators, control characters, leading dots, ≤ 255 bytes keeping the extension), never follow symlinks when writing, cap decoded pixels (≤ 50 MP source, ≤ 16384 px a side), cap animation frames and probe reads, validate upload size (1 B … 100 MB, the backend's `maxUploadBytes`).
- Pure Go (backend, store, `internal/view/media.go`, fake, pure helpers in `internal/ui/gtk`) ≥ 95 % statement coverage with edge cases (empty/nil, oversized, unknown IDs, cancelled ctx, closed backend, malformed files). GTK widget code is covered by display smoke tests (`//go:build !race`, see `sidebar_gtk_test.go`) and screenshots.
- React parity rule (user decision 1A): React wins where it works; where React only stubs or is missing a promised behaviour (download progress, documents saving, lightbox arrows, drag-and-drop) it is built the WhatsApp Web way and recorded as a React-gap ruling in the task report.
- Screenshots: fake scenario `m4` (C2 fixtures `M4ChatID`, `M4GroupID`, `M4Msg*`), light and dark, written by per-task harnesses into `$W4L_SHOTS_DIR` (pattern of `sidebar_shots_gtk_test.go`) and reachable from the CLI through screenshot actions (`--fake m4 --select <jid> --show <action> --screenshot out.png`).
- Do not commit until the task's last step; the controller commits per task.

## Rulings made in this plan (check these)

- **R-M4-1 Animation budget.** GIFs and animated stickers play while visible for at most 3 loops (React's GIF rule, applied to stickers too because React's `<img>` loops forever and the spec's idle-CPU anti-goal wins), then rest on the first frame; click replays. At most 3 GIF streams and 4 animated stickers animate at once; others show their first frame until scrolled into a free slot.
- **R-M4-2 Animated WebP is decoded in pure Go:** the RIFF `ANIM`/`ANMF` container is parsed by our code; each frame's `VP8 `/`VP8L` (+`ALPH`) bitstream is re-wrapped as a still WebP and decoded with `golang.org/x/image/webp`, then composited (blend/dispose flags) and scaled to the sticker box in a worker. No gdk-pixbuf loader or `webp-pixbuf-loader` runtime dependency; frames are pre-rendered (≤ 120 frames, ≤ 24 MB per sticker, else the first frame is shown static).
- **R-M4-3 Downloads.** Images, stickers and GIFs auto-download when bound and visible for 200 ms (React `IntersectionObserver` + 200 ms); videos, audio and documents download on click (React). The bubble's download button and the document button save to the XDG Downloads folder with the suggested name and open a save dialog only on a name clash, then toast "Downloaded: <name>" (React `DownloadImageToFile`); "Save as…" in the message menu always asks.
- **R-M4-4 Progress.** `EventMediaProgress` carries `Progress` 1–99 only when the total size is known (fake; real backend only if D4 adds `file_length`); otherwise the UI shows an indeterminate spinner (React's only state). A click on the spinner/ring cancels.
- **R-M4-5 Sending.** The staged attachment is sent with the composer text as caption by the normal Send button/Enter, and Send is enabled with an empty text while an attachment is staged (React `handleSendMessage`) — requires decision D1. During upload the preview card shows "Sending…" (the pending bubble appears when the backend echoes it after upload; React showed a temp bubble immediately — gap noted).
- **R-M4-6 Videos** play in the lightbox (React: regular videos open full-screen); GIFs play inline muted.
- **R-M4-7 Opening documents** uses `GtkFileLauncher` on the cached file (kept with the document's own safe extension so the right app is picked); executable-looking types (`.desktop`, `.sh`, `.exe`, `.AppImage`, `.run`, `.bin` with an ELF header, `application/x-executable`, `x-sharedlib`, `x-msdownload`, `x-shellscript`, `x-desktop`) are never launched — the click saves instead and toasts why.

## Decisions for the controller (flagged, not decided)

1. **D1 — composer send interception (needed for R-M4-5).** C3's send path (`chatctl.send` → `SendText`/`SendTextWith`) has no hook for an accessory to take over a send or to enable Send with an empty text. Proposed addition to `composerslots.go` (C3, shared):
   ```go
   // SendInterceptor is optional on a ComposerAccessory. On Send (button or the
   // Enter rule) the composer asks interceptors in slot/order; the first one
   // returning true owns this send: the composer neither sends text nor clears
   // itself until done(true) (then it clears the text and calls Sent on every
   // SendOptionSource); done(false) leaves text and options as they are.
   type SendInterceptor interface {
   	PendingSend(chatID string) bool // true: Send is enabled even with empty text
   	InterceptSend(chatID, markup string, opts model.SendOptions, done func(ok bool)) bool
   }
   ```
   `Host.RefreshSendState()` (re-evaluates the Send button after `PendingSend` changes) is part of the same request. **If rejected**, Task 7 puts a caption entry and its own send button inside the preview card (WhatsApp Web media-editor style) and leaves the composer text alone.
2. **D2 — attach-menu items for M6.** React's attach menu holds "📷 Photos & videos", "📄 Document", "📊 Poll", "👤 Contact"; the last two are M6. Either C adds `registerAttachMenuItem(AttachMenuItem{ID, Label string; Icon *iconDef; Order int; Activate func(h *Host, chat model.Chat)})` to `registry.go` (Task 7 builds the menu from it; M6 registers in its own files), **or** Task 7 defines that function in `attach.go` and M6 merges after M4.
3. **D3 — pending echo enrichment.** C1 enriches `SendText`/`Send` results and handler-published messages, but `sendAndStore` (messages.go) publishes the pending echo itself. Task 3 needs that echo to carry `Media` (thumbnail + local file of what we just sent). Confirm C1 calls `b.enrich` on the pending echo; otherwise Task 3 publishes an aux-only `EventMessageUpdate` with `Media` right after `sendAndStore` returns (the bubble shows the placeholder text during the send).
4. **D4 — media metadata columns (optional schema change).** `message_media` has no `file_length`, `seconds`, `ptt` or `waveform`. Without them (this plan's default): document size is shown once downloaded (before: "Document", as React), audio/video duration once downloaded (pure-Go probe), voice notes are recognised by mime (`audio/ogg; codecs=opus`), real downloads show an indeterminate spinner. With user approval of `ALTER TABLE message_media ADD COLUMN file_length INTEGER; … seconds INTEGER; … ptt INTEGER DEFAULT 0` (schema v3), the values flow through the same `model.Media` fields; the change touches `convert.go` and `store/media.go` (outside M4 ownership), so it would be a small follow-up task owned by the controller.
5. **D5 — ownership addendum.** M4 also creates: CSS `css/media-player.css`, `css/media-document.css`, `css/media-lightbox.css`, `css/media-attach.css` (one per wave-B task so they never share a file; all start with `media`), `internal/store/media_summary.go`, test data under `internal/ui/gtk/testdata/media/` and `internal/fake/testdata/` (`sticker_anim.webp`), and `docs/verification/m4-checklist.md`. Per-backend media state is kept in a weak-keyed side table (`weak.Pointer[session]` → state, removed by `runtime.AddCleanup`) so `backend.go`/`session.go` stay untouched; it resets with every login session.

## Review Focus

1. Fast scrolling through a chat with hundreds of images, stickers and GIFs — no decode on the main thread, memory bounded by the texture cache caps, rows keep their reserved box (no jump when pixels arrive), a decode finishing after its row was recycled is dropped; Task 2 tests `TestLoaderStaleResultDropped`, `TestImagePartRecycle`, `TestTextureCacheCaps`.
2. The same media requested by a bubble, the lightbox and "Save as" at once; the last waiter cancelling; logout mid-download — one network fetch, no temp file left behind, final state consistent; Task 1 tests `TestFetchMediaDedup`, `TestFetchMediaCancelLastWaiter`, `TestFetchMediaLogoutMidDownload`.
3. Hostile media: traversal and control characters in document names, a symlink at the save destination, decompression bombs (huge PNG/JPEG dimensions, 10 000-frame WebP), truncated or looping MP4/Ogg boxes — Task 1 `TestMediaFileNameSanitised`, `TestSaveMediaAsRefusesSymlink`, `FuzzProbeDuration`; Task 2 `TestDecodeRejectsBombs`, `FuzzDecodeAnimatedWebP`.
4. Idle CPU with GIFs, animated stickers and voice notes on screen, and after closing the lightbox while a video plays — streams paused and released, tick callbacks removed; Task 4 `TestGIFStopsAfterLoops`, Task 6 `TestLightboxCloseReleasesStream`, Task 8 idle measurement.
5. Attach edge cases: clipboard holding text and an image, a directory or several files dropped, 0-byte and 101 MB files, switching chats with a staged attachment, send failure keeps it staged, outbox temp files removed after send and at startup; Task 7 `TestAttachStateMachine`, `TestPasteImageWins`, `TestDropRules`, `TestOutboxPurge`.

---

## Waves

Precondition: C1, C2 and C3 are merged (registries, `Host`, `model.MediaService`, fake `m4` scenario).

| Wave | Tasks (parallel within a wave, one worktree each) |
|---|---|
| A | Task 1 (backend: download, thumbnails, save, enricher, cache eviction) ‖ Task 2 (UI media core: decoder, texture cache, downloads coordinator, image and sticker parts, `view/media.go`, fake fixtures) |
| B | Task 3 (backend: `SendMedia`, needs Task 1) ‖ Task 4 (video, GIF, audio/voice player, needs Task 2) ‖ Task 5 (documents, save/download, toast, "Save as", needs Task 2) ‖ Task 6 (lightbox, needs Task 2) ‖ Task 7 (attachments: menu, file dialog, preview, paste, drag-and-drop, send; needs Task 2 and D1/D2) |
| C | Task 8 (integration, gallery, idle/RSS measurements, checklist) |

File ownership (disjoint):

| Task | Files (all new) |
|---|---|
| 1 | `internal/backend/media_paths.go`, `media_state.go`, `media_download.go`, `media_service.go`, `media_probe.go`, `media_cache.go`, `thumbs_media.go`, `enrich_media.go` (+ `_test.go` each, `media_probe_fuzz_test.go`); `internal/store/media_summary.go` (+ test) |
| 2 | `internal/view/media.go` (+ test); `internal/ui/gtk/mediadecode.go`, `mediadecode_webp.go`, `mediacache.go`, `medialoader.go`, `mediadownloads.go`, `mediaevents.go`, `mediahooks.go`, `mediaoverlay.go`, `media_image.go`, `media_sticker.go`, `media_shot.go`, `css/media.css`, tests `mediadecode_test.go`, `mediadecode_webp_test.go`, `mediacache_test.go`, `mediadownloads_test.go`, `media_gtk_test.go`, `media_shots_gtk_test.go`, `testdata/media/*`; `internal/fake/media.go`, `mediagen.go`, `fixtures_m4.go` (+ tests), `internal/fake/testdata/sticker_anim.webp` |
| 3 | `internal/backend/upload_send.go`, `upload_build.go`, `upload_detect.go` (+ tests) |
| 4 | `internal/ui/gtk/player.go`, `player_audio.go`, `media_video.go`, `player_shot.go`, `css/media-player.css`, tests `player_test.go`, `player_gtk_test.go`, `player_shots_gtk_test.go` |
| 5 | `internal/ui/gtk/media_document.go`, `mediasave.go`, `css/media-document.css`, tests `mediasave_test.go`, `media_document_gtk_test.go` |
| 6 | `internal/ui/gtk/lightbox.go`, `lightbox_zoom.go`, `lightbox_nav.go`, `lightbox_shot.go`, `css/media-lightbox.css`, tests `lightbox_zoom_test.go`, `lightbox_nav_test.go`, `lightbox_gtk_test.go`, `lightbox_shots_gtk_test.go` |
| 7 | `internal/ui/gtk/attach.go`, `attachpreview.go`, `attachpaste.go`, `attachdrop.go`, `attachfile.go`, `attachsend.go`, `attach_shot.go`, `css/media-attach.css`, tests `attachfile_test.go`, `attachsend_test.go`, `attach_gtk_test.go`, `attach_shots_gtk_test.go` |
| 8 | fixes inside M4-owned files only; `docs/verification/m4-checklist.md`; `internal/ui/gtk/media_bench_gtk_test.go` |

---

### Task 1: Backend media read path — download with progress, thumbnails, save, enricher, cache eviction

**Depends on:** C1. **Runs in parallel with:** Task 2.

**Files:** create `internal/backend/media_paths.go`, `media_state.go`, `media_download.go`, `media_service.go`, `media_probe.go`, `media_cache.go`, `thumbs_media.go`, `enrich_media.go`, `internal/store/media_summary.go`; tests `<file>_test.go` for each plus `media_probe_fuzz_test.go`; test helpers live in `media_testutil_test.go` (a `fakeFileClient` that embeds the shared fake client from `fakeclient_test.go` and adds `DownloadMediaWithPathToFile`, writing scripted bytes in chunks with a hook between chunks). Existing `media.go`, `files.go`, `thumbnail.go`, `store/media.go`, `store/images.go` are read-only (their unexported helpers `writeCacheFile`, `mediaExtension`, `isImageMime`, `generateThumbnail`, `isUnavailableThumbnail`, `thumbnailUnavailable`, `waMedia`, `isImageMedia`, `fetchURL` are reused).

**Interfaces:**

`internal/store/media_summary.go`:
```go
// MediaSummary is a message_media row without blobs, for enriching pages.
type MediaSummary struct {
	Type              int    // backend media type code (mtypes.MediaType)
	Mimetype          string
	Width, Height     int
	FileName          string
	GifPlayback       bool
	FileSHA256        []byte // plaintext SHA-256 (names the cached file); nil = unknown
	HasThumb          bool   // a preview blob is stored (not the "unavailable" marker)
	CanDownload       bool   // direct_path and media_key present
}
// MediaSummaries returns the summaries of the listed messages of one chat
// (absent IDs have no media row). One query per 500 IDs (inChunks); reads
// length(thumbnail) and the marker byte, never the blob.
func (s *Store) MediaSummaries(chatJID string, ids []string) (map[string]MediaSummary, error)
```

`media_paths.go`:
```go
// mediaFileExt is a safe extension for a cached download: the document's own
// extension when it is 1..8 ASCII letters/digits, else mediaExtension(mime).
func mediaFileExt(mime, fileName string) string
// mediaCachePath is <cache>/media/<hex(fileSHA256)><ext>; ok=false when the
// hash is not 32 bytes (no stable name: the download is kept in memory only).
func (b *Backend) mediaCachePath(fileSHA256 []byte, mime, fileName string) (path string, ok bool)
// thumbCachePath is <cache>/thumbs/<hex(sha256(chatID+"\x00"+messageID))>.jpg.
func (b *Backend) thumbCachePath(chatID, messageID string) string
// mediaDownloadName suggests a save name: the stored document name, else
// "<sanitised message ID><ext>"; no separators/control chars/leading dots,
// at most 255 bytes with the extension kept (UTF-8 safe cut).
func mediaDownloadName(messageID, mime, storedName string) string
```

`media_state.go`:
```go
type mediaKey struct{ chatID, messageID string }
type mediaState struct {
	mu        sync.Mutex
	inflight  map[mediaKey]*download
	failed    map[mediaKey]bool // last attempt failed (MediaFailed until retried)
	expired   map[mediaKey]bool // server no longer has it (MediaExpired)
	probes    *probeCache       // (path, size, mtime) → duration; 1024 entries, LRU
	sem       chan struct{}     // maxMediaDownloads
	lastEvict time.Time
}
// mediaFor returns the state of the current login session, creating it on
// first use. Kept in a package-level map keyed by weak.Pointer[session];
// runtime.AddCleanup removes the entry when the session is collected, so a
// Logout starts clean without touching session.go.
func (b *Backend) mediaFor() *mediaState
```

`media_download.go`:
```go
const (
	maxMediaDownloads   = 3
	progressMinInterval = 250 * time.Millisecond
	maxMediaBytes       = 2 << 30 // refuse anything larger while writing
	maxImageReadBytes   = 64 << 20 // image downloads are read back into the image cache
)
// fileDownloader is implemented by waAdapter through the embedded
// *whatsmeow.Client; when the client lacks it the download falls back to
// waClient.Download (bytes, no intermediate progress).
type fileDownloader interface {
	DownloadMediaWithPathToFile(ctx context.Context, directPath string, encFileHash, fileHash, mediaKey []byte,
		mediaType whatsmeow.MediaType, mmsType string, allowNoHash bool, file whatsmeow.File) error
}
// download is one in-flight fetch shared by every waiter.
type download struct {
	done    chan struct{}
	waiters int
	cancel  context.CancelFunc
	media   model.Media // valid after done
	err     error
}
// progressFile wraps the *os.File the download writes (<cache>/media/.part-*,
// 0600): it counts bytes passed to Write (the network phase; decryption uses
// WriteAt) and calls report at most every progressMinInterval.
type progressFile struct{ /* *os.File, written, total, last, report */ }
// classifyDownloadErr maps an error to the state to publish:
// 403/404/410 (whatsmeow.ErrMediaDownloadFailedWith40x), ErrNoURLPresent,
// missing media key/direct path → MediaExpired; context.Canceled → MediaRemote;
// anything else → MediaFailed.
func classifyDownloadErr(err error) model.MediaState
func (b *Backend) joinDownload(ctx context.Context, k mediaKey) (model.Media, error) // waits; last waiter leaving cancels
func (b *Backend) runDownload(k mediaKey, d *download)                               // startBackground; op(context.Background()) so Logout cancels and waits
func (b *Backend) publishMedia(k mediaKey, md model.Media)                          // EventMediaProgress{ChatID, MessageIDs: [id], Media: &copy}
```

`media_service.go` (the read half of `model.MediaService`; the `var _ model.MediaService = (*Backend)(nil)` assertion lives in Task 3's `upload_send.go`):
```go
// FetchMedia returns the media of a message, downloading it when needed.
// Order: op(ctx) → store.MessageWithMedia (model.ErrNotFound wraps
// store.ErrNotFound; deleted or no media row → model.ErrInvalid) → already
// cached (image_index for images/stickers, else the media path exists and is
// a regular file) → touch + return MediaReady → expired this session →
// model.ErrExpired → join or start the shared download (publishes
// Downloading/0, then progress when Media.Size is known, then Ready or
// Failed/Expired/Remote). Images and stickers are read back (≤ 64 MB) into
// store.SaveImage; other media are renamed from the .part file to the media
// path. Ready triggers maybeEvictMedia. Network and disk I/O.
func (b *Backend) FetchMedia(ctx context.Context, chatID, messageID string) (model.Media, error)
// SaveMediaAs copies the downloaded file (FetchMedia first) to destPath:
// destPath must be absolute, its parent an existing directory, destPath not a
// directory and not a symlink (Lstat); written through a temp file in the same
// directory, chmod 0644, fsync, rename (overwrites a regular file the user
// confirmed). model.ErrInvalid for a bad destination.
func (b *Backend) SaveMediaAs(ctx context.Context, chatID, messageID, destPath string) error
// MediaFileName returns mediaDownloadName for the message (no network).
func (b *Backend) MediaFileName(ctx context.Context, chatID, messageID string) (string, error)
```

`thumbs_media.go`:
```go
// MediaThumbnail returns thumbCachePath when it exists (touched); otherwise
// writes it from the stored preview blob; otherwise, for a cached image or
// sticker, generates one (generateThumbnail, existing caps) and stores it with
// CacheThumbnail (the unavailable marker on failure); "" when there is none.
// Disk I/O only, no network.
func (b *Backend) MediaThumbnail(ctx context.Context, chatID, messageID string) (string, error)
```

`media_probe.go` (pure, used by the enricher and by Task 3):
```go
// probeDuration reads at most 64 KiB from the end (Ogg) or walks at most 4096
// boxes (ISO BMFF) and never allocates from untrusted lengths:
// Ogg Opus/Vorbis: last page granule (minus Opus pre-skip) / rate;
// MP4/M4A/3GP: mvhd (v0/v1) duration / timescale; WAV: data size / byte rate.
// 0, ErrUnknownFormat for anything else.
func probeDuration(r io.ReaderAt, size int64, mime string) (time.Duration, error)
// probeVideoSize returns the first video track's tkhd width/height (16.16 fixed).
func probeVideoSize(r io.ReaderAt, size int64) (w, h int, err error)
// isAnimatedWebP reports a VP8X header with the animation flag.
func isAnimatedWebP(head []byte) bool
var ErrUnknownFormat = errors.New("backend: unknown media format")
```

`media_cache.go`:
```go
const (
	defaultMediaCacheLimit int64 = 1 << 30   // <cache>/media
	defaultThumbCacheLimit int64 = 64 << 20  // <cache>/thumbs
	mediaEvictInterval           = 5 * time.Minute
	mediaRecentGrace             = 10 * time.Minute // files touched this recently are never evicted
	staleTempAge                 = time.Hour         // .part-*/.tmp-* older than this are removed
)
// evictDir shrinks dir to maxBytes: stale temp files first, then regular files
// by oldest mtime; skips directories, symlinks (Lstat, never followed), files
// newer than now-grace and names in keep. Returns files removed and bytes freed.
func evictDir(dir string, maxBytes int64, now time.Time, grace time.Duration, keep map[string]bool) (int, int64, error)
// touchFile bumps mtime to now when it is older than one hour (LRU signal; errors ignored).
func touchFile(path string, now time.Time)
// maybeEvictMedia runs evictDir on media/ and thumbs/ in a background task at
// most every mediaEvictInterval and once on the first media operation of a
// session; failures are logged. The image cache keeps its own eviction (store).
func (b *Backend) maybeEvictMedia()
```

`enrich_media.go` (`func init() { registerEnricher("media", enrichMedia) }`):
```go
// enrichMedia attaches Media to image/video/audio/document/sticker messages
// that have a media row (no row → Media stays nil, the UI shows the
// placeholder): Mime, Width/Height, FileName, GIF, Voice (mime is Ogg Opus;
// heuristic, see D4); State from the session state (Downloading+Progress,
// Failed, Expired), else Ready when image_index (store.Images, one batch) or
// the media path has the file (LocalPath set, Size from stat, Duration from
// the probe cache for audio/video), else Remote (Expired when !CanDownload).
// ThumbPath is set only when the thumbnail file already exists (stat; the UI
// asks MediaThumbnail otherwise). One MediaSummaries query per page; no
// network, no blob reads.
func enrichMedia(b *Backend, chatID string, msgs []model.Message)
```

Probe fixtures are built byte-by-byte in the tests (Ogg pages with CRC, ISO BMFF boxes, RIFF/WAVE headers) so no binary test files are needed.

- [ ] **Step 1: Failing tests (pure/store):** `TestMediaSummaries` (no rows, mixed, 1200 IDs across chunks, marker blob → HasThumb false, other chat ignored), `TestMediaFileExt`, `TestMediaFileNameSanitised` (`../../etc/passwd`, `a/b`, `\x00name`, `.hidden`, 300-byte multibyte name keeps `.pdf`, empty → ID + ext, ID with `/`), `TestMediaCachePath` (31/32/33-byte hashes), `TestThumbCachePathStable`, `TestProbeDuration` (Ogg Opus with pre-skip, Ogg Vorbis, MP4 mvhd v0/v1, M4A, WAV, truncated files, box size 0 / size > file / 1-byte loop, 10 000 boxes, garbage → `ErrUnknownFormat`), `TestProbeVideoSize`, `TestIsAnimatedWebP`, `FuzzProbeDuration` (no panic, bounded reads via a counting `ReaderAt`), `TestEvictDir` (under cap no-op, oldest first, grace, keep, symlink skipped and not followed, stale `.part-` removed, fresh `.part-` kept, missing dir), `TestTouchFileThrottled`, `TestClassifyDownloadErr`.
- [ ] **Step 2: Failing tests (backend, fake waClient):** `TestFetchMediaCachedImage`, `TestFetchMediaCachedFile`, `TestFetchMediaDownloadsVideo` (events: Downloading 0 → progress steps when Size known → Ready with LocalPath; file 0600 at the media path; no `.part-` left), `TestFetchMediaFallbackBytes` (client without `fileDownloader`), `TestFetchMediaDedup` (3 waiters → 1 network call), `TestFetchMediaCancelLastWaiter` (two waiters, one cancels → continues; both cancel → aborted, Remote published, temp removed), `TestFetchMediaExpired` (404/410 → `model.ErrExpired`, Expired published, second call returns at once without network), `TestFetchMediaFailedThenRetry`, `TestFetchMediaLogoutMidDownload` (ops cancelled, temp removed, new session state empty), `TestFetchMediaUnknown`/`Deleted`/`NoRow`/`Closed`/`CancelledCtx`, `TestFetchMediaConcurrencyCap` (4th download waits for the semaphore), `TestFetchMediaTooLarge` (writer refuses past `maxMediaBytes`), `TestMediaThumbnail` (cached file, from blob, generated from image + stored, unavailable marker, none, no media row), `TestSaveMediaAs` (happy path 0644, dest dir missing, dest is dir, dest is symlink → refused and target untouched, relative path, overwrite regular file, download needed first), `TestMediaFileName`, `TestEnrichMedia` (every kind and state; voice heuristic; ThumbPath only when the file exists; Ready image via image_index; Duration from probe cache; no media row → nil; one MediaSummaries query per page via a counting store hook), `TestMaybeEvictMediaRateLimited`, `TestMediaStatePerSession` (logout → fresh maps).
- [ ] **Step 3:** Implement. Godoc every function (threading, I/O, events). `mediaFor` side table: `var mediaStates sync.Map // weak.Pointer[session] → *mediaState`.
- [ ] **Step 4:** `go vet ./... && go test -race -cover ./internal/backend/ ./internal/store/` → both ≥ 95 % (list the coverage of each new file); `go test -race ./...` green; `go test -fuzz FuzzProbeDuration -fuzztime 60s ./internal/backend/` clean.
- [ ] **Step 5:** Report (files, coverage, React-gap rulings, whatsmeow line references for the Write/WriteAt split). Controller commits `feat(backend): media downloads with progress, thumbnails, save-as and cache eviction`.

---

### Task 2: UI media core — decoder, texture cache, downloads, image and sticker parts

**Depends on:** C1–C3. **Runs in parallel with:** Task 1 (uses the C2 fake `MediaService` only).

**Files:** create `internal/view/media.go` (+ `media_test.go`); `internal/ui/gtk/mediadecode.go`, `mediadecode_webp.go`, `mediacache.go`, `medialoader.go`, `mediadownloads.go`, `mediaevents.go`, `mediahooks.go`, `mediaoverlay.go`, `media_image.go`, `media_sticker.go`, `media_shot.go`, `css/media.css`; tests `mediadecode_test.go`, `mediadecode_webp_test.go` (incl. `FuzzDecodeAnimatedWebP`), `mediacache_test.go`, `mediadownloads_test.go`, `media_gtk_test.go`, `media_shots_gtk_test.go`; test data `internal/ui/gtk/testdata/media/` (`exif6.jpg` 64×32 with orientation 6, `alpha.png`, `still.webp`, `anim.webp` 3 frames with blend/dispose variety, `anim_lossless.webp`, `bomb.png` header claiming 100 000×100 000). Fake (owned by M4 after C2): `internal/fake/fixtures_m4.go` appends `M4MsgStickerAnimated`, `M4MsgImageNoThumb` (Remote, no preview); `mediagen.go` copies the embedded `internal/fake/testdata/sticker_anim.webp`; tests updated. WebP test files are generated once with `ffmpeg -f lavfi -i testsrc=size=96x96:rate=4 -t 0.75 -loop 0 -c:v libwebp_anim -lossless {0|1}` / `-c:v libwebp` and committed with the command in a `testdata/media/README` line; if no encoder is available, report NEEDS_CONTEXT rather than committing files of unknown origin.

**Interfaces:**

`internal/view/media.go` (pure; React numbers from `MediaContent.tsx`/`MessageItem.tsx`):
```go
const (
	MediaMinW, MediaMaxW, MediaMaxH = 300, 330, 400 // image / GIF bounds
	ImageFallbackW, ImageFallbackH  = 300, 256
	GIFFallbackSize                 = 256
	VideoBoxSize                    = 256 // regular video placeholder (w-64 h-64)
	StickerSize                     = 195 // w-48.75 h-48.75
	AudioW, AudioH                  = 300, 56
	DocumentMinW                    = 240
)
// MediaBox is the box a media bubble reserves before pixels arrive (React
// mediaBox + fallbacks): images and GIFs scale (w,h) into the bounds, widen to
// MediaMinW and clamp the height; unknown dims → fallbacks; stickers fixed;
// regular videos VideoBoxSize square.
func MediaBox(kind model.MessageKind, gif bool, w, h int) (bw, bh int)
type MediaOverlay int
const (
	OverlayNone     MediaOverlay = iota // ready
	OverlayDownload                     // remote: download button
	OverlaySpinner                      // downloading, progress unknown (0)
	OverlayProgress                     // downloading, 1..99 known
	OverlayRetry                        // failed
	OverlayExpired                      // expired: "Media expired"
)
func MediaOverlayOf(md *model.Media) (ov MediaOverlay, progress int) // nil → OverlayDownload
func FormatFileSize(n int64) string      // React formatSize: "0 B", "1023 B", "1 KB", "1.5 MB", "2 GB" (1 decimal, trailing .0 dropped)
func FormatClock(d time.Duration) string // "0:07", "3:12", "1:02:03"; negative → "0:00"
func DocBadge(fileName string) string    // upper-case extension, ≤ 4 runes, "FILE" when none (React)
func FitInto(w, h, maxW, maxH int) (int, int) // contain-scale, never upscales, ≥ 1
```

`mediadecode.go` (pure Go, worker goroutines only):
```go
type fitMode int
const (fitCover fitMode = iota; fitContain)
type decodeLimits struct {
	MaxFileBytes   int64 // 64 MiB
	MaxSourcePixels int64 // 50 MP
	MaxSide         int   // 16384
}
var defaultLimits = decodeLimits{64 << 20, 50_000_000, 16384}
// decodedImage is premultiplied RGBA ready for gdk.MemoryR8G8B8A8Premultiplied.
type decodedImage struct {
	W, H, Stride int
	Pix          []byte
}
// decodeFile sniffs JPEG/PNG/GIF(first frame)/WebP(still), checks DecodeConfig
// against limits before decoding, applies JPEG EXIF orientation, then scales
// (x/image/draw ApproxBiLinear; CatmullRom when fitContain and ≤ 2× down) into
// boxW×boxH device pixels: fitCover fills and centre-crops, fitContain fits.
func decodeFile(path string, boxW, boxH int, fit fitMode, lim decodeLimits) (decodedImage, error)
func decodeBytes(data []byte, boxW, boxH int, fit fitMode, lim decodeLimits) (decodedImage, error)
var ErrTooLarge = errors.New("media: image too large")
var ErrUnsupportedImage = errors.New("media: unsupported image")
```

`mediadecode_webp.go` (pure Go, ruling R-M4-2):
```go
type animFrame struct {
	Img   decodedImage
	Delay time.Duration // ≤ 10 ms in the file → 100 ms (browser rule)
}
type animLimits struct{ MaxFrames int; MaxBytes int64 } // 120 frames, 24 MiB decoded
// decodeAnimatedWebP parses RIFF/WEBP VP8X+ANIM+ANMF, re-wraps each frame's
// VP8/VP8L(+ALPH) as a still WebP, decodes it with x/image/webp, composites on
// the canvas (blend vs no-blend, dispose-to-background), scales each composed
// frame into the box and returns the frames and the loop count (0 = infinite).
// ErrNotAnimated for a still file; ErrTooLarge past the limits (caller shows
// the first frame via decodeFile).
func decodeAnimatedWebP(data []byte, boxW, boxH int, fit fitMode, lim animLimits) ([]animFrame, int, error)
var ErrNotAnimated = errors.New("media: not an animated webp")
```

`mediacache.go`:
```go
// lru is a pure cost-bounded LRU (entries and bytes); tested without a display.
type lru[K comparable, V any] struct{ /* … */ }
func newLRU[K comparable, V any](maxEntries int, maxCost int64) *lru[K, V]
func (c *lru[K, V]) Get(k K) (V, bool)
func (c *lru[K, V]) Add(k K, v V, cost int64) (evicted []V) // cost > maxCost → not cached, returns v
func (c *lru[K, V]) Remove(k K)
func (c *lru[K, V]) Len() int
func (c *lru[K, V]) Cost() int64
type textureKey struct {
	Path       string
	W, H       int // device pixels
	Fit        fitMode
	Anim       bool
}
// textureCache (main thread): chat media 96 entries / 96 MiB; textures are
// dropped from the cache, never unref'd while a widget shows them (GObject refs).
type cachedTexture struct {
	Tex    gdk.Texturer
	Frames []animatedFrame // nil = static
	Loops  int
}
type animatedFrame struct { Tex gdk.Texturer; Delay time.Duration }
```

`medialoader.go`:
```go
type imageRequest struct {
	Path       string
	W, H       int // logical box; multiplied by the widget's scale factor
	Scale      int
	Fit        fitMode
	Anim       bool // try decodeAnimatedWebP first
}
// mediaLoader: 2 worker goroutines, LIFO queue (newest request first: the
// rows the user scrolled to), 64 pending max (oldest dropped and its callback
// never runs), identical requests deduplicated, results cached in the texture
// cache, callbacks on the main thread (Context.Post) only while their ticket
// is still live.
func mediaLoaderFor(h *Host) *mediaLoader
func (l *mediaLoader) Load(req imageRequest, cb func(t cachedTexture, err error)) (cancel func())
func (l *mediaLoader) Idle() bool // no queued or running work (screenshot readiness)
```

`mediadownloads.go`:
```go
// mediaService type-asserts the backend; false hides download/save UI.
func mediaService(h *Host) (model.MediaService, bool)
func mediaDownloadsFor(h *Host) *mediaDownloads
// Start runs FetchMedia off the main thread once per message (idempotent);
// the result is applied with Host.UpdateMessage (Media replaced, copy-on-write).
// Errors other than cancellation leave the state to EventMediaProgress; an
// explicit click on a failed item toasts "Couldn't download media".
func (d *mediaDownloads) Start(chatID, msgID string)
func (d *mediaDownloads) Cancel(chatID, msgID string) // cancels the ctx this coordinator owns
func (d *mediaDownloads) Auto(chatID, msgID string) (cancel func()) // 200 ms debounce then Start (R-M4-3)
// Thumbnail runs MediaThumbnail off-thread, memoised per message (misses too;
// 512 entries); cb on the main thread unless cancelled.
func (d *mediaDownloads) Thumbnail(chatID, msgID string, cb func(path string)) (cancel func())
func (d *mediaDownloads) Settled() bool // nothing in flight (screenshot readiness)
```

`mediaevents.go`: `init()` → `registerEventHandler(model.EventMediaProgress, "media.progress", onMediaProgress)`; `onMediaProgress` ignores events without `Media` or `MessageIDs`, then `h.UpdateMessage(ev.ChatID, ev.MessageIDs[0], func(m model.Message) model.Message { m.Media = ev.Media; return m })`.

`mediahooks.go` (lets wave-B tasks plug in without editing wave-A files):
```go
// setMediaViewer (Task 6) / setMediaSaver (Task 5) are called from init();
// a second call panics. The open* helpers report false when nothing is set.
func setMediaViewer(f func(h *Host, chat model.Chat, msg model.Message))
func setMediaSaver(f func(h *Host, chat model.Chat, msg model.Message))
func openMediaViewer(h *Host, chat model.Chat, msg model.Message) bool
func saveMediaToDownloads(h *Host, chat model.Chat, msg model.Message) bool
```

`mediaoverlay.go` (widget shared by every part):
```go
// mediaOverlay draws the state on top of media: download button (React
// 24 px arrow in a black/50 circle), GtkSpinner (only spins while mapped),
// progress ring (GtkDrawingArea, redrawn only when the value changes), retry
// button, "Media expired" label. Clicks call the callbacks.
type mediaOverlay struct{ /* … */ }
func newMediaOverlay(onDownload, onCancel func()) *mediaOverlay
func (o *mediaOverlay) Root() gtk.Widgetter
func (o *mediaOverlay) Set(ov view.MediaOverlay, progress int)
```

Bubble parts (`registerBubblePart` in `init()`):
- `media_image.go`: `BubblePartSpec{ID: "media.image", Slot: SlotContent, Kinds: []model.MessageKind{model.KindImage}, Caption: CaptionBelow, New: newImagePart}`. Widget: `GtkOverlay{GtkPicture (content-fit cover, size request = view.MediaBox), mediaOverlay, hover download button top-right (React; calls saveMediaToDownloads)}`. Bind: `Media == nil` → return false (placeholder text); reserve the box at once; show the cached texture if present; else the thumbnail (`ThumbPath` or `Thumbnail()`), decoded to the box by the loader; Ready → load `LocalPath` (fitCover); Remote → `Auto`. Click on Ready opens `openMediaViewer`; on Remote starts the download. Unbind cancels every ticket and the auto timer.
- `media_sticker.go`: `BubblePartSpec{ID: "media.sticker", Slot: SlotContent, Kinds: {KindSticker}, Caption: CaptionHidden, BubbleClass: "sticker", New: newStickerPart}`. 195×195 `fitContain`, auto-download, `Anim: true`; animated frames advance from a widget tick callback installed only while mapped and animating, swapping textures by elapsed time; after 3 loops (or the file's loop count if smaller) it rests on frame 0 and removes the tick callback; click replays; a package-level budget of 4 animating stickers (`stickerBudget`, pure acquire/release, tested) — over budget shows frame 0.
- `media_shot.go`: `registerScreenshotAction("media-ready", …)` waits (≤ 5 s) until `mediaLoaderFor(h).Idle()` and `mediaDownloadsFor(h).Settled()` and every visible part has its final texture.

`css/media.css`: `.media-picture` (8 px radius, React `rounded-lg`), `.media-placeholder` (gray-200 / gray-800 dark), `.media-overlay-button` (black/50 circle, hover black/70), `.media-download-corner` (black/70, top-right), `.bubble.sticker` (transparent, no shadow; React `bg-transparent shadow-none`), `.media-expired` label.

- [ ] **Step 1: Failing pure tests:** `TestMediaBox` (React cases: 1600×1200, 600×1600, 100×100, 4000×200, 0×0 → fallbacks, GIF fallback, sticker, video), `TestMediaOverlayOf` (every state, nil, Progress 0/40/100), `TestFormatFileSize` (0, 1, 1023, 1024, 1536, 1 MB, 1.05 GB, negative), `TestFormatClock`, `TestDocBadge` (`report.final.pdf` → `PDF`, `archive.tar.gz` → `GZ`, `noext`, `.bashrc`, `file.verylongext` → 4 runes, multibyte), `TestFitInto`, `TestDecodeFile` (JPEG EXIF 6 rotated, PNG alpha premultiplied, GIF first frame, still WebP, cover crop centre, contain), `TestDecodeRejectsBombs` (bomb.png before allocation, oversized side, file > MaxFileBytes, garbage → `ErrUnsupportedImage`), `TestDecodeAnimatedWebP` (lossy+alpha, lossless, blend/no-blend, dispose, delays ≤ 10 ms → 100 ms, loop count, still → `ErrNotAnimated`, frame limit → `ErrTooLarge`, truncated ANMF, frame outside canvas), `FuzzDecodeAnimatedWebP`, `TestLRU` (entries cap, cost cap, Get refreshes, Add oversize not cached, Remove), `TestStickerBudget`, `TestDownloadsDedupAndCancel` (recorder `MediaService`: Start twice → one call; Cancel; Auto cancelled before 200 ms → no call; Thumbnail memoises misses), `TestOnMediaProgress` (UpdateMessage called with the new pointer; ignores bad events).
- [ ] **Step 2: Failing display tests (`media_gtk_test.go`):** `TestImagePartStates` (Remote → auto download via fake → Ready texture; Failed → retry; Expired label), `TestImagePartRecycle` (image ↔ sticker ↔ text rebinding; no stale texture; tickets cancelled), `TestLoaderStaleResultDropped`, `TestImageBoxReserved` (size request before pixels), `TestStickerAnimatesThenRests` (tick callback removed after loops), `TestTextureCacheCaps` (bind 200 distinct fixture images → cache ≤ caps), `TestMediaProgressEventRebinds` (fake progress 0 → 40 → 80 → Ready shown).
- [ ] **Step 3:** Implement. No `gtk.NewPictureForFilename`, `gdk.NewTextureFromFilename` or gdk-pixbuf calls on the main thread (grep in the report). Textures: `gdk.NewMemoryTexture(w, h, gdk.MemoryR8G8B8A8Premultiplied, glib.NewBytesWithGo(pix), stride)` (`glib` = `gotk4/pkg/glib/v2`) on the main thread.
- [ ] **Step 4:** `go test -race -cover ./internal/view/ ./internal/fake/` (≥ 95 %), pure helpers of `internal/ui/gtk` listed with coverage (≥ 95 %: `mediadecode*.go`, `mediacache.go` lru, `stickerBudget`, `mediadownloads.go` logic), non-race `go test ./internal/ui/gtk/`; `go test -fuzz FuzzDecodeAnimatedWebP -fuzztime 60s ./internal/ui/gtk/`; screenshots `W4L_SHOTS_DIR=… go test ./internal/ui/gtk/ -run TestM4MediaShots` → `m4-chat-media-{light,dark}.png` (`M4ChatID`: landscape + portrait + tiny image, sticker, GIF/video/audio/doc placeholders), `m4-group-states-{light,dark}.png` (`M4GroupID`: Remote, Downloading 40 %, Failed, Expired); `--fake m4 --select <M4ChatID> --show media-ready --screenshot` works from the CLI.
- [ ] **Step 5:** Report (pure-function coverage table, main-thread decode grep, React-gap rulings R-M4-1/2/3). Controller commits `feat(ui): media core with off-thread decoding, image and sticker bubbles`.

---

### Task 3: Backend upload path — `SendMedia`

**Depends on:** Task 1 (`media_paths.go`, `media_probe.go`), decision D3. **Runs in parallel with:** Tasks 4–7.

**Files:** create `internal/backend/upload_send.go`, `upload_build.go`, `upload_detect.go`; tests `upload_send_test.go`, `upload_build_test.go`, `upload_detect_test.go` (fake waClient from `fakeclient_test.go`, wrapped in a test type that also implements `readerUploader`). Reused unexported helpers (read-only): `quotedContext`, `mentionJIDs`, `mergeMentions`, `sendAndStore`, `readUpload`, `maxUploadBytes`, `maxTextBytes`, `generateThumbnail`, `fileBase`, `b.enrich`.

**Interfaces:**

`upload_detect.go` (pure):
```go
// detectMime sniffs the first 512 bytes (net/http.DetectContentType plus
// signatures it lacks: WebP, Ogg Opus vs Vorbis, MP4/3GP/M4A ftyp brands, PDF,
// ZIP-based office files by extension) and falls back to the extension, then
// "application/octet-stream". Parameters are kept for Ogg ("audio/ogg; codecs=opus").
func detectMime(head []byte, name string) string
// checkAttachment validates kind against mime (wrapping model.ErrInvalid):
// KindImage: image/jpeg|png|webp|gif; KindSticker: image/webp only;
// KindVideo: video/mp4|video/3gpp (other video/* must be sent as documents);
// KindAudio: audio/*; Voice requires audio/ogg with Opus; GIF only with KindVideo;
// KindDocument: anything; any other kind → ErrInvalid.
func checkAttachment(att model.Attachment, mime string) error
```

`upload_build.go`:
```go
// preparedUpload is what we know about the file before uploading.
type preparedUpload struct {
	Kind          model.MessageKind
	Path, Mime    string
	FileName      string // documents: sanitised att.FileName or base name
	Size          int64
	Width, Height int           // images/stickers (DecodeConfig), videos (probeVideoSize)
	Duration      time.Duration // audio/video (probeDuration); 0 = unknown
	Thumb         []byte        // JPEG preview: images and stickers via generateThumbnail; nil otherwise
	Animated      bool          // stickers: isAnimatedWebP
}
// prepareUpload stats (regular file, 1..maxUploadBytes, symlinks resolved once
// with EvalSymlinks then re-checked), reads the head, detects/validates mime,
// probes dims/duration and builds the thumbnail. Disk I/O only.
func prepareUpload(att model.Attachment) (preparedUpload, error)
// buildMediaMessage fills the proto the way WhatsApp clients do: URL,
// DirectPath, MediaKey, FileEncSHA256, FileSHA256, FileLength from the upload;
// Mimetype; Caption (image/video/document only); JPEGThumbnail; Width/Height;
// Seconds; PTT (voice); GifPlayback (+ GifAttribution none); FileName and
// Title (documents); IsAnimated (stickers); ContextInfo (quote + mentions).
func buildMediaMessage(p preparedUpload, up whatsmeow.UploadResponse, caption string, ci *waE2E.ContextInfo, att model.Attachment) *waE2E.Message
// readerUploader is implemented by waAdapter (embedded *whatsmeow.Client);
// files over streamUploadThreshold (16 MiB) are streamed with a 0600 temp file
// in <cache>/media instead of being read into memory.
type readerUploader interface {
	UploadReader(ctx context.Context, plaintext io.Reader, tempFile io.ReadWriteSeeker, appInfo whatsmeow.MediaType) (whatsmeow.UploadResponse, error)
}
const streamUploadThreshold = 16 << 20
```

`upload_send.go`:
```go
var _ model.MediaService = (*Backend)(nil)
// SendMedia uploads att and sends it to chatID. Steps: op(ctx) → loggedIn →
// parseJID → len(Caption) ≤ maxTextBytes → prepareUpload → quotedContext(opts.QuotedID)
// + mentions from the caption → upload (Upload or UploadReader) → place a copy
// of the file at mediaCachePath(up.FileSHA256, …) (hard link, else copy;
// images and stickers via store.SaveImage after the send because the ID is
// needed) so our own bubble is Ready without downloading → sendAndStore →
// enrich the result (and per D3 the echo). Returns the message with its final
// status (StatusFailed + error when the send failed after storing). Caption is
// ignored for audio and stickers. Network and disk I/O.
func (b *Backend) SendMedia(ctx context.Context, chatID string, att model.Attachment, opts model.SendOptions) (model.Message, error)
```

- [ ] **Step 1: Failing tests:** `TestDetectMime` (JPEG, PNG, GIF, WebP still/animated, MP4/3GP/M4A brands, Ogg Opus vs Vorbis, PDF, DOCX by extension, empty head, unknown → octet-stream), `TestCheckAttachment` (table of every kind × mime, Voice with mp3 → ErrInvalid, GIF with image → ErrInvalid, sticker PNG → ErrInvalid, unknown kind), `TestPrepareUpload` (missing, directory, symlink to file accepted, symlink loop, 0 bytes, `maxUploadBytes`+1, image dims + thumbnail, the C2 `sample.webm` as `KindVideo` → ErrInvalid (send as document), a synthetic MP4 (ftyp/moov/mvhd/trak/tkhd boxes written by the test) → dims + duration, a synthetic Ogg Opus voice note → duration), `TestBuildMediaMessage` (each kind: every field above; caption dropped for audio/sticker; document name sanitised; mentions and quote in ContextInfo), `TestSendMediaHappyPath` (each kind: upload called with the right `MediaType`, proto captured from `SendMessage`, echo + result carry Media with LocalPath, status Sent), `TestSendMediaStreamsLargeFile` (UploadReader used above the threshold; temp file removed), `TestSendMediaReply` (QuotedID → ContextInfo.StanzaID/Participant), `TestSendMediaErrors` (closed backend, cancelled ctx, not logged in, bad JID, caption too long, upload failure → nothing stored, send failure → StatusFailed + error), `TestSendMediaEchoHasMedia` (D3).
- [ ] **Step 2:** Implement.
- [ ] **Step 3:** `go test -race -cover ./internal/backend/` ≥ 95 %; `go test -race ./...` green; `go vet ./...`.
- [ ] **Step 4:** Report. Controller commits `feat(backend): send media attachments with thumbnails and metadata`.

---

### Task 4: Video, GIF and audio/voice player

**Depends on:** Task 2. **Runs in parallel with:** Tasks 3, 5, 6, 7.

**Files:** create `internal/ui/gtk/player.go`, `player_audio.go`, `media_video.go`, `player_shot.go`, `css/media-player.css`; tests `player_test.go`, `player_gtk_test.go`, `player_shots_gtk_test.go`.

**Interfaces:**

`player.go`:
```go
// mediaStream wraps a GtkMediaFile for one file. Created only when playback
// is requested (or a GIF becomes visible), released (gtk_media_file_clear +
// drop refs) on Unbind/unmap. Error() non-nil (no GTK media backend, missing
// codec) switches the owner to its "Open externally" fallback (GtkFileLauncher).
type mediaStream struct{ /* *gtk.MediaFile, notify handlers */ }
func newMediaStream(path string, muted, loop bool) *mediaStream
func (s *mediaStream) Paintable() gdk.Paintabler
func (s *mediaStream) Play()
func (s *mediaStream) Pause()
func (s *mediaStream) Seek(fraction float64)
func (s *mediaStream) Position() (pos, dur time.Duration)
func (s *mediaStream) OnChange(f func()) // notify::timestamp|playing|ended|prepared|error, coalesced to one idle
func (s *mediaStream) Release()
// activePlayer: starting one audio/video pauses the previous (WhatsApp).
func claimPlayback(s *mediaStream)
// Pure helpers (tested without a display):
type gifLoops struct{ max, done int }      // ended() → replay?; reset() on click
func newGIFLoops(max int) gifLoops
func (g *gifLoops) Ended() (replay bool)
func (g *gifLoops) Reset()
type streamBudget struct{ max, used int } // ≤ 3 GIF streams (R-M4-1)
func (b *streamBudget) Acquire() bool
func (b *streamBudget) Release()
func seekFraction(x, width float64) float64             // clamp 0..1
func playerLabel(pos, dur time.Duration, playing bool) string // "0:03 / 0:07" while playing/paused mid-way, else total ("0:07"); unknown dur → "--:--"
```

`media_video.go`: `BubblePartSpec{ID: "media.video", Slot: SlotContent, Kinds: {KindVideo}, Caption: CaptionBelow, New: newVideoPart}`.
- Regular video (`!Media.GIF`): 256×256 placeholder with the thumbnail (cover) and a centred play button (React); click → `openMediaViewer` (Task 6 plays it; the lightbox downloads if needed); with no viewer registered the click downloads and launches the system player.
- GIF: box `view.MediaBox(KindVideo, true, …)`; auto-download (`Auto`); when Ready and a budget slot is free: `GtkPicture` showing `mediaStream(path, muted=true, loop=false)` paintable, autoplay, `gifLoops(3)` on `ended`, click replays; over budget or Pause → thumbnail/first frame. Unbind/unmap releases the stream and the budget slot.

`player_audio.go`: `BubblePartSpec{ID: "media.audio", Slot: SlotContent, Kinds: {KindAudio}, Caption: CaptionHidden, New: newAudioPart}`. Layout 300×56 (React): play/pause button (Remote → download button; Downloading → overlay spinner/ring with cancel; Failed → retry; Expired → label), a `GtkScale` seek bar (drag seeks; updates from `OnChange` only while playing — no timer), `playerLabel`, and a microphone glyph for `Media.Voice` (sender avatar is M5/not in React). Duration before playback from `Media.Duration` (Task 1 probe), else from the prepared stream. Ended → back to 0, paused.

`player_shot.go`: `registerScreenshotAction("audio-paused-mid", …)` — prepares `M4MsgVoice`, seeks to 50 %, pauses, waits for the label; `registerScreenshotAction("gif-first-frame", …)` — GIF part paused at frame 0 (deterministic image).

`css/media-player.css`: `.audio-player` (gray-200/800 pill, 300×56), `.audio-play` (green circle), `.audio-seek` trough/slider colours light/dark, `.video-play` (black/55 circle, white triangle), `.voice-mic`.

- [ ] **Step 1: Failing pure tests:** `TestGIFLoops` (3 loops then stop; reset; max 0/1), `TestStreamBudget`, `TestSeekFraction`, `TestPlayerLabel` (unknown dur, hours, playing at 0, ended).
- [ ] **Step 2: Failing display tests:** `TestVideoPartOpensViewer` (hook called with the message; no hook → download requested), `TestGIFPlaysAndStops` (fake `sample.webm` GIF: stream created when Ready and mapped; after 3 `ended` → paused, tick-free; click replays) — skip with a logged reason when `newMediaStream` reports no media backend; `TestGIFStopsAfterLoops` (no `GtkMediaFile` left playing; budget released on unbind), `TestAudioPartStates` (Remote/Downloading/Ready/Failed/Expired), `TestAudioSingleActive` (playing a second pauses the first), `TestAudioPartRecycle` (stream released on rebind), `TestPlayerFallbackWithoutBackend` (forced stream error → "Open externally" button).
- [ ] **Step 3:** Implement; GStreamer runtime check documented: GTK's media backend (`libgtk-4-media-gstreamer` on Debian/Ubuntu, built into GTK on Arch/Fedora), `gst-plugins-good` (qtdemux, matroska, vpx), `gst-plugins-base` (ogg, opus), `gst-libav` (H.264/AAC) — list in the report for M7 packaging.
- [ ] **Step 4:** pure helpers ≥ 95 %; non-race `go test ./internal/ui/gtk/`; screenshots `m4-player-{light,dark}.png` (`M4ChatID` scrolled to audio, voice mid-way paused, GIF first frame, video placeholder); idle CPU with the m4 chat open after GIFs finished < 0.3 s / 5 s (`ps -o time` method from M2 Task 8).
- [ ] **Step 5:** Report (codec list, idle CPU numbers). Controller commits `feat(ui): video, GIF and voice note playback`.

---

### Task 5: Documents, download to folder, "Save as…" and the download toast

**Depends on:** Task 2. **Runs in parallel with:** Tasks 3, 4, 6, 7.

**Files:** create `internal/ui/gtk/media_document.go`, `mediasave.go`, `css/media-document.css`; tests `mediasave_test.go`, `media_document_gtk_test.go`.

**Interfaces:**

`mediasave.go`:
```go
// downloadsDir is glib.GetUserSpecialDir(UserDirectoryDownload), else
// $HOME/Downloads, else the home directory (getters injectable for tests).
func downloadsDir() string
// downloadTarget joins dir and a sanitised name (same rules as the backend's
// mediaDownloadName; "" → "download"); pure.
func downloadTarget(dir, suggested string) string
// riskyToOpen reports executable-looking documents (R-M4-7); pure.
func riskyToOpen(fileName, mime string, head []byte) bool
// saveToDownloads (registered with setMediaSaver in init): off-thread
// MediaFileName → target; if the target exists (Lstat) → saveAsDialog with that
// folder and name ("File already exists. Save as…", React); else SaveMediaAs;
// toast "Downloaded: <name>" or "Couldn't save <name>". Main thread entry.
func saveToDownloads(h *Host, chat model.Chat, msg model.Message)
// saveAsDialog: GtkFileDialog.Save (title "Save as", initial name, initial
// folder = downloadsDir, modal to Host.Window()); on a chosen path → SaveMediaAs
// off-thread → same toasts. Cancel/dismiss is silent.
func saveAsDialog(h *Host, chat model.Chat, msg model.Message, folder, name string)
// openDocument: Ready → riskyToOpen ? saveToDownloads + toast "Saved instead
// of opening <name>" : GtkFileLauncher(LocalPath).Launch (always-ask off);
// launch failure → toast "No app to open <name>" and offer saveAsDialog.
func openDocument(h *Host, chat model.Chat, msg model.Message)
```
`init()` also registers `registerMessageAction(MessageAction{ID: "media.saveas", Label: i18n.T("Save as…"), Order: 60, Visible: isSavableMedia /* image, video, audio, document, sticker; not deleted; MediaService present */, Activate: …saveAsDialog with the suggested name})`.

`media_document.go`: `BubblePartSpec{ID: "media.document", Slot: SlotContent, Kinds: {KindDocument}, Caption: CaptionBelow, New: newDocumentPart}`. React card (min width 240, black/5 / white/5 rounded box): coloured badge (React red-500 tile with a folded corner, `view.DocBadge`), file name (middle ellipsis, tooltip = full name), subtitle `view.FormatFileSize(Media.Size)` when `Size > 0` else "Document" (+ " · " + badge when known), round download button (outlined, React) → `saveToDownloads` (downloads first if needed; overlay shows progress while downloading). Click on the card body: Ready → `openDocument`; Remote → `mediaDownloadsFor(h).Start` (then opens when Ready if the user is still on the chat — one-shot flag cleared on Unbind). Failed/Expired as `mediaOverlay`.

`css/media-document.css`: `.doc-card`, `.doc-badge` (red-500, white bold 10 px, folded corner via a nested box), `.doc-name`, `.doc-meta` (opacity .6), `.doc-button` (gray-300/600 border circle).

- [ ] **Step 1: Failing pure tests:** `TestDownloadsDir` (XDG set, unset → HOME/Downloads, neither → home), `TestDownloadTarget` (traversal, separators, empty, long name), `TestRiskyToOpen` (each listed extension/mime, ELF header, `.pdf` with ELF header → risky, plain pdf/docx/png → false, case-insensitive), `TestIsSavableMedia`.
- [ ] **Step 2: Failing display tests:** `TestDocumentPartStates` (each state; size vs "Document"; long name ellipsized), `TestSaveToDownloadsNoClash` (temp HOME; fake `SaveMediaAs`; toast text), `TestSaveToDownloadsClashOpensDialog` (dialog constructor injected; no write before choice), `TestSaveAsAction` (menu action visible for media only, hidden for deleted and text), `TestOpenDocumentRisky` (launcher not called; saved + toast), `TestDocumentRecycle`.
- [ ] **Step 3:** Implement; the save dialog and launcher are created through package-level constructor vars so tests never open portals.
- [ ] **Step 4:** pure helpers ≥ 95 %; non-race GTK tests; screenshots `m4-documents-{light,dark}.png` (`M4MsgDoc`, `M4MsgDocLongName`, a downloading doc), `m4-download-toast-light.png` (toast "Downloaded: report.pdf" after the screenshot action `download-toast` saves `M4MsgDoc` into a temp folder).
- [ ] **Step 5:** Report. Controller commits `feat(ui): documents, save to downloads and save as`.

---

### Task 6: Lightbox

**Depends on:** Task 2. **Runs in parallel with:** Tasks 3, 4, 5, 7.

**Files:** create `internal/ui/gtk/lightbox.go`, `lightbox_zoom.go`, `lightbox_nav.go`, `lightbox_shot.go`, `css/media-lightbox.css`; tests `lightbox_zoom_test.go`, `lightbox_nav_test.go`, `lightbox_gtk_test.go`, `lightbox_shots_gtk_test.go`.

**Interfaces:**

`lightbox_zoom.go` (pure):
```go
const (minZoom, maxZoom, clickZoom, zoomStep = 1.0, 4.0, 1.5, 1.25)
type zoomState struct {
	Scale        float64 // 1 = fit to the viewport (React max 92vw × 92vh)
	OffX, OffY   float64 // scroll offsets in content pixels
}
// ZoomAt changes the scale (clamped) keeping the content point under (px,py)
// fixed; returns the new state for viewport (vw,vh) and fitted image (iw,ih).
func (z zoomState) ZoomAt(factor, px, py, vw, vh, iw, ih float64) zoomState
func (z zoomState) Toggle(px, py, vw, vh, iw, ih float64) zoomState // fit ↔ clickZoom (React click)
func (z zoomState) Pan(dx, dy, vw, vh, iw, ih float64) zoomState   // clamped to content
func fitSize(iw, ih, vw, vh int) (int, int)                        // contain, 92 % of the viewport, never upscales
```

`lightbox_nav.go` (pure):
```go
// mediaNav keeps the neighbours of the shown message, newest → oldest, from
// MediaGallery pages (GalleryMedia: images, videos, GIFs). It never holds more
// than 3 pages; Next/Prev return "" at the ends or before the page arrived.
type mediaNav struct{ /* items []string, cursors, current */ }
func newMediaNav(current model.Message) *mediaNav
func (n *mediaNav) AddPage(msgs []model.Message, older bool) // dedupes, keeps order
func (n *mediaNav) Older() (string, bool)  // ← (React has no arrows; WhatsApp Web: left = older)
func (n *mediaNav) Newer() (string, bool)  // →
func (n *mediaNav) NeedOlder() (*model.Cursor, bool)
func (n *mediaNav) NeedNewer() (*model.Cursor, bool)
```

`lightbox.go` (registered with `setMediaViewer` in `init()`):
```go
// openLightbox shows Host.ShowPage(FullPage{ID: "lightbox", Body, OnClose}):
// black/90 backdrop; top bar (sender name, date/time, Save → saveMediaToDownloads
// when set, close ×); centre: GtkScrolledWindow + GtkPicture for images
// (decoded off-thread by mediaLoaderFor(h) at min(viewport×scale×maxZoom, 4096)
// px, fitContain; the chat thumbnail/texture is shown at once, upscaled, with
// a spinner until the full image arrives; Remote → mediaDownloadsFor(h).Start),
// or GtkVideo(mediaStream(LocalPath)) autoplay with built-in controls for
// videos (GIFs loop inside the lightbox while it is open). Arrows ←/→ and two
// side buttons navigate via mediaNav when the backend implements
// model.MediaGallery (else hidden). Keys: Escape closes (FullPage rule),
// Left/Right navigate, plus/minus/0 zoom, Space toggles video play.
// Ctrl+scroll and GtkGestureZoom zoom at the pointer; GtkGestureDrag pans when
// zoomed; a click on the image toggles fit ↔ 1.5×; a click on the backdrop
// closes (React). Closing releases the stream, cancels decodes and downloads
// it started, and drops the full-size texture.
func openLightbox(h *Host, chat model.Chat, msg model.Message)
```

`lightbox_shot.go`: screenshot actions `lightbox` (`M4MsgImage`), `lightbox-zoom` (`M4MsgImage` at 2× centred), `lightbox-portrait` (`M4MsgImagePortrait`), `lightbox-video` (`M4MsgVideo`, paused at 0 for determinism; skipped with a reason when no media backend).

`css/media-lightbox.css`: `.lightbox` (rgba(0,0,0,.9)), `.lightbox-close` (white/80, hover white, 30 px ×), `.lightbox-nav` (round white/10 buttons), `.lightbox-bar` (white text).

- [ ] **Step 1: Failing pure tests:** `TestZoomAt` (anchor stays put, clamps 1..4, at edges), `TestToggle`, `TestPan` (clamped, no pan at fit), `TestFitSize` (landscape, portrait, tiny never upscaled, zero sizes), `TestMediaNav` (pages newest→oldest, dedupe, ends, page cap 3, NeedOlder/NeedNewer cursors, current not in first page).
- [ ] **Step 2: Failing display tests:** `TestLightboxOpensAndCloses` (Escape, ×, backdrop click; `OnClose` once), `TestLightboxKeyboardNav` (fake `MediaGallery`: Right/Left move, ends stop, buttons hidden without `MediaGallery`), `TestLightboxZoomKeys`, `TestLightboxRemoteDownloads` (thumbnail then full texture), `TestLightboxCloseReleasesStream` (video: stream released, no tick callbacks), `TestLightboxChatSwitchCloses` (page closed on chat switch/logout via C3 rules).
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** pure helpers ≥ 95 %; non-race GTK tests; screenshots `m4-lightbox-{light,dark}.png`, `m4-lightbox-zoom-light.png`, `m4-lightbox-video-dark.png`.
- [ ] **Step 5:** Report (React-gap rulings: arrows, zoom range, video in lightbox). Controller commits `feat(ui): media lightbox with zoom and keyboard navigation`.

---

### Task 7: Sending attachments — attach menu, file dialog, preview, paste, drag-and-drop

**Depends on:** Task 2 (loader for the preview), decisions D1 and D2. **Runs in parallel with:** Tasks 3–6 (sends through the C2 fake `SendMedia`).

**Files:** create `internal/ui/gtk/attach.go`, `attachpreview.go`, `attachpaste.go`, `attachdrop.go`, `attachfile.go`, `attachsend.go`, `attach_shot.go`, `css/media-attach.css`; tests `attachfile_test.go`, `attachsend_test.go`, `attach_gtk_test.go`, `attach_shots_gtk_test.go`.

**Interfaces:**

`attachfile.go` (pure):
```go
const maxAttachBytes = 100 << 20 // backend maxUploadBytes
// classifyAttachment maps a detected mime to the kind React picks
// (image/* → image, video/mp4|3gpp → video, other video/* → document,
// audio/* → audio, else document); webp may be toggled to sticker.
func classifyAttachment(mime string) model.MessageKind
func canToggleSticker(mime string) bool // image/webp (React "Send as sticker")
// sniffFile reads ≤ 512 bytes and returns mime, size; rejects directories,
// non-regular files, 0 bytes and > maxAttachBytes with user-facing errors.
func sniffFile(path string) (mime string, size int64, err error)
// outbox: $XDG_CACHE_HOME/whats4linux/outbox (0700), files 0600, never
// following symlinks; paste-<random>.png names.
func outboxDir() (string, error)
func writeOutbox(data []byte, ext string) (string, error)
func purgeOutbox(dir string, olderThan time.Duration, now time.Time) error
// encodeTexturePNG converts a GdkTextureDownloader buffer (format
// R8G8B8A8 premultiplied, stride) to PNG bytes; rejects > 50 MP.
func encodeTexturePNG(w, h, stride int, pix []byte) ([]byte, error)
// attachState is the staged-attachment state machine per chat:
// Empty → Staged(att, temp bool) → Sending → (Empty on success | Staged on failure);
// Replace/Remove/ChatSwitch from Staged drop it (temp files deleted).
type attachState struct{ /* … */ }
func (s *attachState) Stage(att model.Attachment, temp bool) (dropTemp string)
func (s *attachState) Remove() (dropTemp string)
func (s *attachState) BeginSend(caption string) (model.Attachment, bool)
func (s *attachState) Finish(ok bool) (dropTemp string)
func (s *attachState) Staged() (model.Attachment, bool)
func (s *attachState) Sending() bool
```

`attach.go`: `registerComposerAccessory(ComposerAccessorySpec{ID: "attach", Slot: ComposerAttach, New: newAttachButton})` — paperclip icon button (replaces the decorative icon), tooltip "Attach"; opens a popover menu (React, w-48 rounded-xl): "📷 Photos & videos" (`GtkFileDialog.Open`, filter "Photos & videos" image/* + video/*), "📄 Document" (no filter), followed by D2 items. One file (React single input).

`attachpreview.go`: `registerComposerAccessory(ComposerAccessorySpec{ID: "attach.preview", Slot: ComposerAbove, Order: 10, New: newAttachPreview})`; implements `SendInterceptor` (D1). Card (React `ImagePreview`/`FilePreview`): images/webp → thumbnail decoded by `mediaLoaderFor(h)` (max-h 160 px, `fitContain`); others → type emoji (React `FILE_TYPE_ICONS`), name, `(size/1024).toFixed(2) KB` (React); "Send as sticker"/"Send as image" toggle for webp; remove ✕ (red). While sending: spinner + "Sending…" and the card is inert. `SetChat` drops the staged item (temp file deleted).

`attachpaste.go`: in a `registerStartup("attach.paste", …)` hook, connects `paste-clipboard` on `Host.ComposerView()`: when the clipboard formats contain `GdkTexture` (or `image/png`/`image/jpeg`), stop the signal emission, `ReadTextureAsync`, download pixels with `gdk.NewTextureDownloader` (`SetFormat(MemoryR8G8B8A8Premultiplied)`; refuse > 50 MP), then off-thread `encodeTexturePNG` + `writeOutbox` → stage as `KindImage`, `Mime "image/png"`. An image wins over text (React). Also purges outbox files older than 24 h off-thread at startup.

`attachdrop.go`: `registerStartup("attach.drop", …)` adds a `GtkDropTarget` (`SetGTypes(gdk.GTypeFileList, gdk.GTypeTexture)`, action COPY) to `Host.ChatArea()` and `Host.ComposerView()`; `.drop-active` CSS class on enter/leave; FileList → first regular file staged (toast "Only one file can be attached at a time" when several, "Folders can't be sent" for a directory); Texture → as paste. Ignored when no chat is open.

`attachsend.go`:
```go
// sendStaged (InterceptSend): BeginSend → off-thread MediaService.SendMedia
// (opts as given by the composer) → main thread: Finish(ok), done(ok); error →
// toast "Message not sent" (M2 wording) and the item stays staged. No
// MediaService → the accessory is not registered as visible (attach hidden).
func (p *attachPreview) InterceptSend(chatID, markup string, opts model.SendOptions, done func(ok bool)) bool
func (p *attachPreview) PendingSend(chatID string) bool
```

`attach_shot.go`: actions `attach-menu` (menu open), `attach-image` (stages fixture `M4MsgImage`'s generated PNG from `fake.Options.MediaDir`, composer text "Look at this"), `attach-document` (stages a generated PDF), `attach-drop` (drop highlight on).

`css/media-attach.css`: `.attach-card`, `.attach-thumb` (max-height 160, rounded), `.attach-meta`, `.attach-remove` (red-500), `.attach-toggle`, `.drop-active` (dashed green outline on the chat area).

- [ ] **Step 1: Failing pure tests:** `TestClassifyAttachment` (table), `TestCanToggleSticker`, `TestSniffFile` (dir, fifo, 0 B, 100 MiB + 1, symlink to file, unreadable), `TestOutbox` (dir 0700, file 0600, symlinked dir refused, random names unique), `TestOutboxPurge` (old removed, fresh kept, non-regular skipped), `TestEncodeTexturePNG` (round-trip pixels incl. alpha, stride padding, > 50 MP rejected, short buffer rejected), `TestAttachStateMachine` (every transition; temp file reported for deletion exactly once; BeginSend twice → false; Finish(false) keeps it).
- [ ] **Step 2: Failing tests with the recorder `MediaService` (`attachsend_test.go`, no display):** `TestInterceptSendPassesCaptionAndOptions` (markup with mention tokens, QuotedID), `TestInterceptSendFailureKeepsStaged`, `TestPendingSendEnablesEmptyText`, `TestNoMediaServiceNoIntercept`.
- [ ] **Step 3: Failing display tests (`attach_gtk_test.go`):** `TestAttachMenu` (items, order, D2 items appear), `TestFileDialogStages` (dialog constructor injected returns a fixture path), `TestPasteImageWins` (clipboard with text + texture → staged image, text not inserted; text only → normal paste), `TestDropRules` (one file, several files, directory, texture, no chat open), `TestChatSwitchDropsStaged`, `TestWebpStickerToggle`, `TestSendClearsComposer` (via D1 `done(true)`).
- [ ] **Step 4:** Implement (dialogs/clipboard behind injectable constructors for tests).
- [ ] **Step 5:** pure helpers ≥ 95 %; non-race GTK tests; screenshots `m4-attach-menu-{light,dark}.png`, `m4-attach-image-{light,dark}.png`, `m4-attach-document-light.png`, `m4-attach-drop-dark.png`.
- [ ] **Step 6:** Report (D1/D2 outcome used, React-gap rulings: drag-and-drop, "Sending…" card). Controller commits `feat(ui): send attachments with captions, paste and drag-and-drop`.

---

### Task 8: Integration, measurements, gallery and verification checklist

**Depends on:** Tasks 1–7 merged.

**Files:** fixes only inside M4-owned files; create `internal/ui/gtk/media_bench_gtk_test.go`, `docs/verification/m4-checklist.md`.

- [ ] **Step 1:** `go vet ./... && go test -race ./...` plus non-race `go test ./internal/ui/gtk/ ./cmd/`; coverage table for every M4 pure file (≥ 95 %); fuzzers 60 s each clean.
- [ ] **Step 2: Measurements (fake `m4`, 1280×800, default renderer from M2 Task 6):** idle CPU on the m4 chat after GIFs and stickers rested < 0.3 s / 5 s; idle with the lightbox open on an image < 0.3 s / 5 s; RSS after scrolling the m4 group (a generated 300-image variant via `TestM4ScrollCost` in `media_bench_gtk_test.go`) three times top↔bottom stays within texture-cache caps + 60 MB of the M2 baseline; frame time while flinging ≤ M2 `scroll_bench` + 20 %. Record numbers in the report.
- [ ] **Step 3: Gallery (light + dark)** collected from the task harnesses into `.superpowers/sdd/<m4 ledger>/shots/`: chat media, states, stickers, player, documents, toast, lightbox (+zoom, +video), attach menu/image/document/drop.
- [ ] **Step 4:** Write `docs/verification/m4-checklist.md`: steps for the user with a real account — receive and view image (thumbnail → full, lightbox zoom/arrows/Esc), portrait and tiny images, static and animated stickers, GIF (plays 3×, click replays), video (lightbox playback, seek), voice note and audio file (play, seek, single active), documents (size after download, open, risky type saved instead, save to Downloads + toast, name clash → dialog, "Save as…"), expired media from old history, download cancel/retry, send each kind from the attach menu with a caption and as a reply, paste a screenshot, drag a file and a folder, send a WebP as sticker, offline send failure keeps the attachment, cache folder sizes after use; expected results per step; required GStreamer packages.
- [ ] **Step 5:** Report. Controller commits `docs: milestone 4 verification checklist` (plus `fix(…)` commits for integration fixes).

---

## Appendix A — React → native map

| React (`git show 6709253:frontend/src/…`) | Native |
|---|---|
| `MediaContent.tsx` `mediaBox`, fallbacks, `MEDIA_*` | `view.MediaBox` (Task 2) |
| image `<img>` + hover download button, thumbnail placeholder, spinner | `media_image.go`, `mediaoverlay.go` |
| `IntersectionObserver` + 200 ms auto-download (image/sticker/GIF) | `mediaDownloads.Auto` |
| `LRUCache` (48 entries / 32 MB data URLs) | `textureCache` (96 entries / 96 MiB decoded) |
| GIF `<video autoPlay muted>` + `MAX_GIF_LOOPS = 3`, click replays | `media_video.go`, `gifLoops` |
| video thumbnail + play → lightbox | `media_video.go` → `openMediaViewer` |
| `<audio controls>` | `player_audio.go` |
| sticker `w-48.75 h-48.75`, transparent bubble | `media_sticker.go`, `BubbleClass "sticker"` |
| `MessageItem.tsx` document card, `formatSize`, extension tile | `media_document.go`, `view.FormatFileSize`, `view.DocBadge` |
| `DownloadImageToFile` (~/Downloads, dialog on clash, "Downloaded: …") | `mediasave.go` `saveToDownloads` |
| `Lightbox.tsx` (Esc, × , backdrop click, click-zoom 1.5×, video autoplay) | `lightbox.go` (+ arrows, wheel/pinch zoom, pan) |
| `ChatInput.tsx` attach menu, `FilePreview`, `ImagePreview`, sticker toggle | `attach.go`, `attachpreview.go` |
| `ChatDetail.tsx` `handleSendMessage` (caption = input text), `onPaste` | `attachsend.go` (D1), `attachpaste.go` |

## Appendix B — data flow

```
bind row ─▶ media part ─▶ Media nil? ─▶ placeholder text (C3 fallback)
                      └▶ reserve view.MediaBox ─▶ texture cache hit? ─▶ show
                                               └▶ thumb (ThumbPath | MediaThumbnail) ─▶ loader (worker decode) ─▶ show
                      └▶ Remote & auto kind ─▶ Auto (200 ms) ─▶ FetchMedia (goroutine)
backend FetchMedia ─▶ EventMediaProgress(Downloading/n, Ready, Failed, Expired)
  ─▶ registerEventHandler("media.progress") ─▶ Host.UpdateMessage(Media = ev.Media) ─▶ row rebinds ─▶ loader decodes LocalPath
send: attach menu / paste / drop ─▶ attachState.Stage ─▶ Send (D1 InterceptSend) ─▶ SendMedia (goroutine)
  ─▶ upload ─▶ cache copy ─▶ sendAndStore ─▶ EventNewMessage (enriched, D3) ─▶ bubble Ready without download
```
