package gallery

import (
	"bytes"
	"cmp"
	"context"
	cryptorand "crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/telegram/message"
	"github.com/gotd/td/telegram/query"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
	"github.com/jackc/pgx/v5"

	"github.com/tgdrive/teldrive/v2/internal/catalog"
	"github.com/tgdrive/teldrive/v2/internal/channels"
	"github.com/tgdrive/teldrive/v2/internal/telegramstore"
)

var (
	ErrImportAlreadyRunning = errors.New("a Telegram import is already running for this user")
	ErrRunnerUnavailable    = errors.New("Telegram user client runner is unavailable")
	ErrDialogNotFound       = errors.New("Telegram group or channel was not found in your dialogs")
)

const (
	maxImportedPhotoBytes = 25 << 20 // 25 MiB safety cap for compressed Telegram photos
	importBatchSize       = 50
	importBatchDelay      = 150 * time.Millisecond
)

type Importer struct {
	store    *Store
	runner   telegramstore.Runner
	channels *channels.Service
	catalog  *catalog.Service
	indexer  *Indexer
	logger   *slog.Logger

	mu     sync.Mutex
	states map[int64]*userImportState
}

type userImportState struct {
	status ImportStatus
	cancel context.CancelFunc
}

func NewImporter(store *Store, runner telegramstore.Runner, channelSvc *channels.Service, catalogSvc *catalog.Service, indexer *Indexer, logger *slog.Logger) *Importer {
	if logger == nil {
		logger = slog.Default()
	}
	return &Importer{
		store:    store,
		runner:   runner,
		channels: channelSvc,
		catalog:  catalogSvc,
		indexer:  indexer,
		logger:   logger,
		states:   make(map[int64]*userImportState),
	}
}

func (imp *Importer) Status(userID int64) ImportStatus {
	imp.mu.Lock()
	defer imp.mu.Unlock()
	if st, ok := imp.states[userID]; ok {
		return st.status
	}
	return ImportStatus{Status: "idle"}
}

func (imp *Importer) Cancel(userID int64) bool {
	imp.mu.Lock()
	defer imp.mu.Unlock()
	st, ok := imp.states[userID]
	if !ok || st.status.Status != "running" || st.cancel == nil {
		return false
	}
	st.cancel()
	return true
}

// ListDialogs returns all Telegram groups (basic chats), supergroups, channels,
// and Saved Messages accessible by the authenticated user.
func (imp *Importer) ListDialogs(ctx context.Context, userID int64) ([]TelegramDialog, error) {
	if imp == nil || imp.runner == nil {
		return nil, ErrRunnerUnavailable
	}
	counts, err := imp.store.ImportedCountsByChat(ctx, userID)
	if err != nil {
		return nil, err
	}

	dialogs := make([]TelegramDialog, 0, 16)
	seen := make(map[string]struct{})
	addDialog := func(d TelegramDialog) {
		key := fmt.Sprintf("%s:%d", d.ChatType, d.ChatID)
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		d.ImportedCount = counts[d.ChatID]
		dialogs = append(dialogs, d)
	}

	// Always include Saved Messages as an importable source.
	addDialog(TelegramDialog{
		ChatID:   userID,
		ChatType: "saved",
		Title:    "Saved Messages",
	})

	err = imp.runner.Run(ctx, userID, telegramstore.OperationManage, func(runCtx context.Context, api *tg.Client) error {
		iter := query.GetDialogs(api).BatchSize(100).Iter()
		for iter.Next(runCtx) {
			el := iter.Value()
			switch peer := el.Peer.(type) {
			case *tg.InputPeerChat:
				chat, ok := el.Entities.Chat(peer.ChatID)
				if !ok || chat.ID == 0 || chat.Deactivated || chat.Left {
					continue
				}
				addDialog(TelegramDialog{
					ChatID:   chat.ID,
					ChatType: "chat",
					Title:    strings.TrimSpace(chat.Title),
				})
			case *tg.InputPeerChannel:
				ch, ok := el.Entities.Channel(peer.ChannelID)
				if !ok || ch.ID == 0 || ch.Left {
					continue
				}
				chatType := "channel"
				if ch.Megagroup || ch.Gigagroup {
					chatType = "supergroup"
				}
				addDialog(TelegramDialog{
					ChatID:   ch.ID,
					ChatType: chatType,
					Title:    strings.TrimSpace(ch.Title),
					Username: ch.Username,
				})
			}
		}
		return iter.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("list Telegram dialogs: %w", err)
	}

	slices.SortFunc(dialogs, func(a, b TelegramDialog) int {
		if a.ChatType == "saved" && b.ChatType != "saved" {
			return -1
		}
		if b.ChatType == "saved" && a.ChatType != "saved" {
			return 1
		}
		return cmp.Or(cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)), cmp.Compare(a.ChatID, b.ChatID))
	})
	return dialogs, nil
}

func (imp *Importer) StartImport(ctx context.Context, userID int64, req ImportRequest) (ImportStatus, error) {
	if imp == nil || imp.runner == nil {
		return ImportStatus{}, ErrRunnerUnavailable
	}
	chatType := strings.ToLower(strings.TrimSpace(req.ChatType))
	switch chatType {
	case "chat", "supergroup", "channel", "saved":
	default:
		return ImportStatus{}, ErrInvalidInput
	}
	if req.ChatID == 0 && chatType != "saved" {
		return ImportStatus{}, ErrInvalidInput
	}
	if chatType == "saved" {
		req.ChatID = userID
	}

	includePhotos := true
	if req.IncludePhotos != nil {
		includePhotos = *req.IncludePhotos
	}
	includeVideos := true
	if req.IncludeVideos != nil {
		includeVideos = *req.IncludeVideos
	}
	if !includePhotos && !includeVideos {
		return ImportStatus{}, ErrInvalidInput
	}

	imp.mu.Lock()
	if cur, ok := imp.states[userID]; ok && cur.status.Status == "running" {
		imp.mu.Unlock()
		return ImportStatus{}, ErrImportAlreadyRunning
	}
	now := time.Now().UTC()
	jobCtx, cancel := context.WithCancel(context.Background())
	st := &userImportState{
		status: ImportStatus{
			JobID:     uuid.NewString(),
			ChatID:    req.ChatID,
			ChatType:  chatType,
			Status:    "running",
			StartedAt: &now,
		},
		cancel: cancel,
	}
	imp.states[userID] = st
	initial := st.status
	imp.mu.Unlock()

	go imp.runImport(jobCtx, userID, req, chatType, includePhotos, includeVideos)
	return initial, nil
}

func (imp *Importer) updateState(userID int64, fn func(*ImportStatus)) {
	imp.mu.Lock()
	defer imp.mu.Unlock()
	if st, ok := imp.states[userID]; ok {
		fn(&st.status)
	}
}

func (imp *Importer) finishState(userID int64, status, errMsg string) {
	now := time.Now().UTC()
	imp.updateState(userID, func(s *ImportStatus) {
		s.Status = status
		s.LastError = errMsg
		s.FinishedAt = &now
	})
}

func (imp *Importer) runImport(ctx context.Context, userID int64, req ImportRequest, chatType string, includePhotos, includeVideos bool) {
	destChannelID, err := imp.channels.Resolve(ctx, userID, 0)
	if err != nil {
		imp.finishState(userID, "failed", fmt.Sprintf("resolve storage channel: %v", err))
		return
	}

	err = imp.runner.Run(ctx, userID, telegramstore.OperationManage, func(runCtx context.Context, api *tg.Client) error {
		sourcePeer, chatTitle, err := resolveSourcePeer(runCtx, api, chatType, req.ChatID)
		if err != nil {
			return err
		}
		if chatTitle == "" {
			chatTitle = fmt.Sprintf("Telegram %s %d", chatType, req.ChatID)
		}
		imp.updateState(userID, func(s *ImportStatus) { s.ChatTitle = chatTitle })

		destChannel, err := resolveDestChannel(runCtx, api, destChannelID)
		if err != nil {
			return fmt.Errorf("resolve destination storage channel: %w", err)
		}
		destPeer := &tg.InputPeerChannel{
			ChannelID:  destChannel.ChannelID,
			AccessHash: destChannel.AccessHash,
		}

		// Ensure destination folder in Teldrive: /Imported/<folderName>
		folderName := strings.TrimSpace(req.FolderName)
		if folderName == "" {
			folderName = sanitizeFolderName(chatTitle)
		}
		parentFolderID, err := imp.ensureImportFolder(runCtx, userID, folderName)
		if err != nil {
			return fmt.Errorf("prepare destination folder: %w", err)
		}

		// Optionally create/attach an Album for this imported group.
		var albumID *uuid.UUID
		if title := strings.TrimSpace(req.AlbumTitle); title != "" {
			album, err := imp.store.EnsureAlbumByTitle(runCtx, userID, title)
			if err != nil {
				return fmt.Errorf("prepare album: %w", err)
			}
			id := album.ID
			albumID = &id
			imp.updateState(userID, func(s *ImportStatus) { s.AlbumID = &id })
		}

		offsetID := 0
		maxImports := req.Limit
		importedCount := 0

		for {
			if runCtx.Err() != nil {
				return runCtx.Err()
			}
			hist, err := api.MessagesGetHistory(runCtx, &tg.MessagesGetHistoryRequest{
				Peer:     sourcePeer,
				OffsetID: offsetID,
				Limit:    importBatchSize,
			})
			if err != nil {
				return fmt.Errorf("fetch Telegram history: %w", err)
			}
			modified, ok := hist.AsModified()
			if !ok {
				break
			}
			msgs := modified.GetMessages()
			if len(msgs) == 0 {
				break
			}

			minMsgID := 0
			for _, rawMsg := range msgs {
				if runCtx.Err() != nil {
					return runCtx.Err()
				}
				msg, ok := rawMsg.(*tg.Message)
				if !ok {
					continue
				}
				if minMsgID == 0 || msg.ID < minMsgID {
					minMsgID = msg.ID
				}
				imp.updateState(userID, func(s *ImportStatus) { s.Scanned++ })

				if msg.Media == nil {
					continue
				}

				already, checkErr := imp.store.IsMessageImported(runCtx, userID, req.ChatID, int64(msg.ID))
				if checkErr != nil {
					imp.logger.Warn("gallery.import_check_failed", "msg_id", msg.ID, "error", checkErr)
					continue
				}
				if already {
					imp.updateState(userID, func(s *ImportStatus) { s.Skipped++ })
					continue
				}

				// Prevent re-importing messages if user selected their own Teldrive storage channel.
				if chatType == "channel" && req.ChatID == destChannelID {
					imp.updateState(userID, func(s *ImportStatus) { s.Skipped++ })
					continue
				}

				okImported, importErr := imp.importSingleMessage(
					runCtx, api, userID, req.ChatID, chatType, msg,
					destChannelID, destPeer, parentFolderID, albumID,
					includePhotos, includeVideos,
				)
				if importErr != nil {
					imp.logger.Warn("gallery.import_message_failed", "chat_id", req.ChatID, "msg_id", msg.ID, "error", importErr)
					imp.updateState(userID, func(s *ImportStatus) {
						s.Failed++
						s.LastError = importErr.Error()
					})
					continue
				}
				if okImported {
					importedCount++
					imp.updateState(userID, func(s *ImportStatus) { s.Imported++ })
					if maxImports > 0 && importedCount >= maxImports {
						return nil
					}
				}
			}

			if len(msgs) < importBatchSize || minMsgID == 0 || minMsgID == offsetID {
				break
			}
			offsetID = minMsgID

			// Polite pacing to respect Telegram rate limits & keep 2 GB VPS smooth.
			select {
			case <-runCtx.Done():
				return runCtx.Err()
			case <-time.After(importBatchDelay):
			}
		}
		return nil
	})

	if imp.indexer != nil {
		imp.indexer.Trigger()
	}

	if err != nil {
		if errors.Is(err, context.Canceled) {
			imp.finishState(userID, "cancelled", "")
			return
		}
		imp.finishState(userID, "failed", err.Error())
		return
	}
	imp.finishState(userID, "completed", "")
}

func (imp *Importer) importSingleMessage(
	ctx context.Context,
	api *tg.Client,
	userID, sourceChatID int64,
	chatType string,
	msg *tg.Message,
	destChannelID int64,
	destPeer *tg.InputPeerChannel,
	parentFolderID uuid.UUID,
	albumID *uuid.UUID,
	includePhotos, includeVideos bool,
) (bool, error) {
	msgDate := time.Unix(int64(msg.Date), 0).UTC()

	switch media := msg.Media.(type) {
	case *tg.MessageMediaDocument:
		doc, ok := media.Document.(*tg.Document)
		if !ok || doc.Size <= 0 {
			return false, nil
		}
		fileName, width, height, durationMs := extractDocumentInfo(doc, msg.ID, msgDate)
		mediaType, supported := ClassifyMedia(doc.MimeType, fileName)
		if !supported {
			return false, nil
		}
		if (mediaType == MediaTypePhoto && !includePhotos) || (mediaType == MediaTypeVideo && !includeVideos) {
			return false, nil
		}

		// Zero-bandwidth server-side copy into Teldrive's active Storage Channel!
		destMsgID, copiedSize, err := serverSideCopyDocument(ctx, api, destPeer, doc)
		if err != nil {
			return false, fmt.Errorf("copy document msg %d: %w", msg.ID, err)
		}
		if copiedSize <= 0 {
			copiedSize = doc.Size
		}

		fileID, err := imp.persistImportedFile(ctx, importedFileRecord{
			UserID:          userID,
			ParentID:        parentFolderID,
			Name:            fileName,
			MIMEType:        doc.MimeType,
			Size:            copiedSize,
			ChannelID:       destChannelID,
			DestMessageID:   destMsgID,
			SourceChatID:    sourceChatID,
			SourceChatType:  chatType,
			SourceMessageID: int64(msg.ID),
			SourceDate:      msgDate,
			MediaType:       mediaType,
			Width:           width,
			Height:          height,
			DurationMs:      durationMs,
			AlbumID:         albumID,
		})
		if err != nil {
			return false, err
		}
		if imp.catalog != nil {
			imp.catalog.InvalidateFiles(ctx, userID, fileID)
		}
		return true, nil

	case *tg.MessageMediaPhoto:
		if !includePhotos {
			return false, nil
		}
		photo, ok := media.Photo.(*tg.Photo)
		if !ok || photo.ID == 0 {
			return false, nil
		}
		thumbType, width, height := largestPhotoSize(photo)
		if thumbType == "" {
			return false, nil
		}
		photoBytes, err := downloadPhotoBytes(ctx, api, photo, thumbType)
		if err != nil {
			return false, fmt.Errorf("download compressed photo msg %d: %w", msg.ID, err)
		}
		if len(photoBytes) == 0 {
			return false, nil
		}

		// Extract dimensions/EXIF if present in downloaded JPEG.
		meta := ExtractPhotoMetadata(photoBytes)
		if meta.Width > 0 {
			width = meta.Width
		}
		if meta.Height > 0 {
			height = meta.Height
		}
		takenAt := msgDate
		if meta.TakenAt != nil {
			takenAt = *meta.TakenAt
		}

		fileName := fmt.Sprintf("IMG_%s_msg%d.jpg", takenAt.Format("20060102_150405"), msg.ID)
		destMsgID, storedSize, err := uploadPhotoAsDocument(ctx, api, destPeer, fileName, photoBytes)
		if err != nil {
			return false, fmt.Errorf("store photo msg %d: %w", msg.ID, err)
		}

		fileID, err := imp.persistImportedFile(ctx, importedFileRecord{
			UserID:          userID,
			ParentID:        parentFolderID,
			Name:            fileName,
			MIMEType:        "image/jpeg",
			Size:            storedSize,
			ChannelID:       destChannelID,
			DestMessageID:   destMsgID,
			SourceChatID:    sourceChatID,
			SourceChatType:  chatType,
			SourceMessageID: int64(msg.ID),
			SourceDate:      takenAt,
			MediaType:       MediaTypePhoto,
			Width:           width,
			Height:          height,
			ThumbReady:      true,
			AlbumID:         albumID,
		})
		if err != nil {
			return false, err
		}
		if imp.catalog != nil {
			imp.catalog.InvalidateFiles(ctx, userID, fileID)
		}
		return true, nil
	}

	return false, nil
}

type importedFileRecord struct {
	UserID          int64
	ParentID        uuid.UUID
	Name            string
	MIMEType        string
	Size            int64
	ChannelID       int64
	DestMessageID   int64
	SourceChatID    int64
	SourceChatType  string
	SourceMessageID int64
	SourceDate      time.Time
	MediaType       MediaType
	Width           int
	Height          int
	DurationMs      int
	ThumbReady      bool
	AlbumID         *uuid.UUID
}

func (imp *Importer) persistImportedFile(ctx context.Context, rec importedFileRecord) (uuid.UUID, error) {
	tx, err := imp.store.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	defer tx.Rollback(ctx)

	filesTbl := imp.store.tbl("files")
	partsTbl := imp.store.tbl("file_parts")
	metaTbl := imp.store.tbl("file_media_metadata")
	afTbl := imp.store.tbl("gallery_album_files")

	// Guarantee unique filename within destination folder by appending msg ID if needed.
	name := rec.Name
	var conflict bool
	if err := tx.QueryRow(ctx, fmt.Sprintf(`
		SELECT EXISTS(
			SELECT 1 FROM %s WHERE user_id = $1 AND parent_id = $2 AND name = $3 AND status = 'active'
		)
	`, filesTbl), rec.UserID, rec.ParentID, name).Scan(&conflict); err != nil {
		return uuid.Nil, err
	}
	if conflict {
		ext := filepath.Ext(name)
		base := strings.TrimSuffix(name, ext)
		name = fmt.Sprintf("%s_msg%d%s", base, rec.SourceMessageID, ext)
	}

	fileID := uuid.New()
	if _, err := tx.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (id, user_id, parent_id, name, kind, mime_type, size, encryption, status, mod_time)
		VALUES ($1, $2, $3, $4, 'file', $5, $6, FALSE, 'active', $7)
	`, filesTbl), fileID, rec.UserID, rec.ParentID, name, rec.MIMEType, rec.Size, rec.SourceDate.UTC()); err != nil {
		return uuid.Nil, fmt.Errorf("insert imported file: %w", err)
	}

	if _, err := tx.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (file_id, part_no, channel_id, message_id, plain_size, stored_size)
		VALUES ($1, 1, $2, $3, $4, $4)
	`, partsTbl), fileID, rec.ChannelID, rec.DestMessageID, rec.Size); err != nil {
		return uuid.Nil, fmt.Errorf("insert imported file part: %w", err)
	}

	var wPtr, hPtr, dPtr *int
	if rec.Width > 0 {
		w := rec.Width
		wPtr = &w
	}
	if rec.Height > 0 {
		h := rec.Height
		hPtr = &h
	}
	if rec.DurationMs > 0 {
		d := rec.DurationMs
		dPtr = &d
	}
	thumbStatus := string(ThumbStatusPending)
	if rec.ThumbReady {
		thumbStatus = string(ThumbStatusReady)
	}
	if _, err := tx.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (file_id, user_id, media_type, taken_at, width, height, duration_ms, thumb_status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, metaTbl), fileID, rec.UserID, string(rec.MediaType), rec.SourceDate.UTC(), wPtr, hPtr, dPtr, thumbStatus); err != nil {
		return uuid.Nil, fmt.Errorf("insert imported media metadata: %w", err)
	}

	if err := imp.store.RecordImportedMessage(ctx, tx, rec.UserID, rec.SourceChatID, rec.SourceChatType, rec.SourceMessageID, fileID, rec.SourceDate); err != nil {
		return uuid.Nil, fmt.Errorf("record imported ledger: %w", err)
	}

	if rec.AlbumID != nil {
		if _, err := tx.Exec(ctx, fmt.Sprintf(`
			INSERT INTO %s (album_id, file_id) VALUES ($1, $2) ON CONFLICT DO NOTHING
		`, afTbl), *rec.AlbumID, fileID); err != nil {
			return uuid.Nil, fmt.Errorf("link imported file to album: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, err
	}
	return fileID, nil
}

func (imp *Importer) ensureImportFolder(ctx context.Context, userID int64, subFolder string) (uuid.UUID, error) {
	rootID, err := imp.ensureFolder(ctx, userID, nil, "Imported")
	if err != nil {
		return uuid.Nil, err
	}
	return imp.ensureFolder(ctx, userID, &rootID, subFolder)
}

func (imp *Importer) ensureFolder(ctx context.Context, userID int64, parentID *uuid.UUID, name string) (uuid.UUID, error) {
	filesTbl := imp.store.tbl("files")
	var id uuid.UUID
	var err error
	if parentID == nil {
		err = imp.store.pool.QueryRow(ctx, fmt.Sprintf(`
			SELECT id FROM %s
			WHERE user_id = $1 AND parent_id IS NULL AND name = $2 AND kind = 'folder' AND status = 'active'
			LIMIT 1
		`, filesTbl), userID, name).Scan(&id)
	} else {
		err = imp.store.pool.QueryRow(ctx, fmt.Sprintf(`
			SELECT id FROM %s
			WHERE user_id = $1 AND parent_id = $2 AND name = $3 AND kind = 'folder' AND status = 'active'
			LIMIT 1
		`, filesTbl), userID, *parentID, name).Scan(&id)
	}
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, err
	}
	folder, err := imp.catalog.CreateFolder(ctx, catalog.CreateFolderInput{
		UserID:   userID,
		ParentID: parentID,
		Name:     name,
		ModTime:  time.Now().UTC(),
	})
	if err != nil {
		// Handle rare race where folder was created concurrently.
		if errors.Is(err, catalog.ErrConflict) {
			return imp.ensureFolder(ctx, userID, parentID, name)
		}
		return uuid.Nil, err
	}
	return uuid.UUID(folder.ID.Bytes), nil
}

func resolveSourcePeer(ctx context.Context, api *tg.Client, chatType string, chatID int64) (tg.InputPeerClass, string, error) {
	if chatType == "saved" {
		return &tg.InputPeerSelf{}, "Saved Messages", nil
	}
	iter := query.GetDialogs(api).BatchSize(100).Iter()
	for iter.Next(ctx) {
		el := iter.Value()
		switch peer := el.Peer.(type) {
		case *tg.InputPeerChat:
			if chatType == "chat" && peer.ChatID == chatID {
				title := ""
				if c, ok := el.Entities.Chat(peer.ChatID); ok {
					title = c.Title
				}
				return peer, strings.TrimSpace(title), nil
			}
		case *tg.InputPeerChannel:
			if (chatType == "channel" || chatType == "supergroup") && peer.ChannelID == chatID {
				title := ""
				if ch, ok := el.Entities.Channel(peer.ChannelID); ok {
					title = ch.Title
				}
				return peer, strings.TrimSpace(title), nil
			}
		}
	}
	if err := iter.Err(); err != nil {
		return nil, "", err
	}
	return nil, "", ErrDialogNotFound
}

func resolveDestChannel(ctx context.Context, api *tg.Client, channelID int64) (*tg.InputChannel, error) {
	resp, err := api.ChannelsGetChannels(ctx, []tg.InputChannelClass{&tg.InputChannel{ChannelID: channelID}})
	if err != nil {
		return nil, err
	}
	for _, chat := range resp.GetChats() {
		if ch, ok := chat.(*tg.Channel); ok {
			return ch.AsInput(), nil
		}
	}
	return nil, telegramstore.ErrInvalidChannel
}

func serverSideCopyDocument(ctx context.Context, api *tg.Client, destPeer *tg.InputPeerChannel, doc *tg.Document) (int64, int64, error) {
	var randBytes [8]byte
	if _, err := cryptorand.Read(randBytes[:]); err != nil {
		return 0, 0, err
	}
	resp, err := api.MessagesSendMedia(ctx, &tg.MessagesSendMediaRequest{
		Silent: true,
		Peer:   destPeer,
		Media: &tg.InputMediaDocument{
			ID: &tg.InputDocument{
				ID:            doc.ID,
				AccessHash:    doc.AccessHash,
				FileReference: doc.FileReference,
			},
		},
		RandomID: int64(binary.BigEndian.Uint64(randBytes[:])),
	})
	if err != nil {
		return 0, 0, err
	}
	return extractSentMessageID(resp)
}

func uploadPhotoAsDocument(ctx context.Context, api *tg.Client, destPeer *tg.InputPeerChannel, name string, data []byte) (int64, int64, error) {
	uploaded, err := uploader.NewUploader(api).
		WithThreads(1).
		Upload(ctx, uploader.NewUpload(name, bytes.NewReader(data), int64(len(data))))
	if err != nil {
		return 0, 0, err
	}
	doc := message.UploadedDocument(uploaded).Filename(name).MIME("image/jpeg").ForceFile(true)
	resp, err := message.NewSender(api).To(destPeer).Media(ctx, doc)
	if err != nil {
		return 0, 0, err
	}
	return extractSentMessageID(resp)
}

func extractSentMessageID(resp tg.UpdatesClass) (int64, int64, error) {
	updates, ok := resp.(*tg.Updates)
	if !ok {
		return 0, 0, fmt.Errorf("unexpected Telegram send response %T", resp)
	}
	for _, u := range updates.Updates {
		cm, ok := u.(*tg.UpdateNewChannelMessage)
		if !ok {
			continue
		}
		m, ok := cm.Message.(*tg.Message)
		if !ok {
			continue
		}
		if media, ok := m.Media.(*tg.MessageMediaDocument); ok {
			if doc, ok := media.Document.(*tg.Document); ok {
				return int64(m.ID), doc.Size, nil
			}
		}
		return int64(m.ID), 0, nil
	}
	return 0, 0, telegramstore.ErrMessageNotFound
}

func extractDocumentInfo(doc *tg.Document, msgID int, msgDate time.Time) (name string, width, height, durationMs int) {
	for _, attr := range doc.Attributes {
		switch a := attr.(type) {
		case *tg.DocumentAttributeFilename:
			if strings.TrimSpace(a.FileName) != "" {
				name = strings.TrimSpace(a.FileName)
			}
		case *tg.DocumentAttributeVideo:
			width = a.W
			height = a.H
			if a.Duration > 0 {
				durationMs = int(a.Duration * 1000)
			}
		case *tg.DocumentAttributeImageSize:
			width = a.W
			height = a.H
		}
	}
	if name == "" {
		ext := ".bin"
		if exts, _ := mime.ExtensionsByType(doc.MimeType); len(exts) > 0 {
			ext = exts[0]
		} else if strings.HasPrefix(doc.MimeType, "video/") {
			ext = ".mp4"
		} else if strings.HasPrefix(doc.MimeType, "image/") {
			ext = ".jpg"
		}
		prefix := "MEDIA"
		if strings.HasPrefix(doc.MimeType, "video/") {
			prefix = "VID"
		} else if strings.HasPrefix(doc.MimeType, "image/") {
			prefix = "IMG"
		}
		name = fmt.Sprintf("%s_%s_msg%d%s", prefix, msgDate.Format("20060102_150405"), msgID, ext)
	}
	return name, width, height, durationMs
}

func largestPhotoSize(photo *tg.Photo) (thumbType string, width, height int) {
	bestArea := 0
	for _, sz := range photo.Sizes {
		switch s := sz.(type) {
		case *tg.PhotoSize:
			area := s.W * s.H
			if area >= bestArea {
				bestArea = area
				thumbType = s.Type
				width = s.W
				height = s.H
			}
		case *tg.PhotoSizeProgressive:
			area := s.W * s.H
			if area >= bestArea {
				bestArea = area
				thumbType = s.Type
				width = s.W
				height = s.H
			}
		}
	}
	return thumbType, width, height
}

func downloadPhotoBytes(ctx context.Context, api *tg.Client, photo *tg.Photo, thumbType string) ([]byte, error) {
	loc := &tg.InputPhotoFileLocation{
		ID:            photo.ID,
		AccessHash:    photo.AccessHash,
		FileReference: photo.FileReference,
		ThumbSize:     thumbType,
	}
	var buf bytes.Buffer
	w := &limitedBufferWriter{buf: &buf, remaining: maxImportedPhotoBytes}
	if _, err := downloader.NewDownloader().Download(api, loc).Stream(ctx, w); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type limitedBufferWriter struct {
	buf       *bytes.Buffer
	remaining int64
}

func (w *limitedBufferWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, errors.New("photo exceeds maximum import size")
	}
	n, err := w.buf.Write(p)
	w.remaining -= int64(n)
	return n, err
}

func sanitizeFolderName(name string) string {
	name = strings.TrimSpace(name)
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "\x00", "")
	name = strings.TrimSpace(replacer.Replace(name))
	if name == "" || name == "." || name == ".." {
		return "Telegram Group"
	}
	if len(name) > 80 {
		name = strings.TrimSpace(name[:80])
	}
	return name
}
