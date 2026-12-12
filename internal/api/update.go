package api

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/ly215684/mssh/internal/events"
	"github.com/ly215684/mssh/internal/model"
)

// updateCheckTimeout 是检查更新的最长等待时间。
const updateCheckTimeout = 90 * time.Second

// UpdateService 提供自动更新：检查、下载、安装，状态经 update-event 推送。
type UpdateService struct {
	mu sync.Mutex
	// pending 是本次会话检查到的新版本
	pending *mygo.Update
	// downloaded 表示新版本已下载并完成签名校验
	downloaded bool
}

// Active 报告当前安装是否支持自动更新（dev / 不可写目录为 false）。
func (s *UpdateService) Active() bool {
	return mygo.Updater.Enabled()
}

// Check 检查新版本，返回版本号；已是最新或不可更新时返回 nil。
func (s *UpdateService) Check(ctx context.Context) (*string, error) {
	if !mygo.Updater.Enabled() {
		return nil, nil
	}
	events.UpdateEventEvent.Broadcast(model.UpdateEvent{Type: "checking"})

	ctx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()

	update, err := mygo.Updater.Check(ctx)
	if err != nil {
		if errors.Is(err, mygo.ErrUpdatesDisabled) {
			return nil, nil
		}
		s.emitError(err.Error())
		return nil, nil
	}
	if update == nil {
		events.UpdateEventEvent.Broadcast(model.UpdateEvent{Type: "not-available"})
		return nil, nil
	}

	s.mu.Lock()
	s.pending = update
	s.downloaded = false
	s.mu.Unlock()

	version := update.Version
	events.UpdateEventEvent.Broadcast(model.UpdateEvent{
		Type:    "available",
		Payload: &model.UpdatePayload{Version: version},
	})
	return &version, nil
}

// Download 下载已检查到的新版本，下载进度经 progress 事件推送。
func (s *UpdateService) Download(ctx context.Context) error {
	s.mu.Lock()
	update := s.pending
	s.mu.Unlock()
	if update == nil {
		s.emitError("没有可下载的更新，请先检查更新")
		return nil
	}

	var progressMu sync.Mutex
	start := time.Now()
	var lastBytes int64
	lastAt := start
	lastEmit := start

	err := update.Install(ctx, func(downloaded, total int64) {
		now := time.Now()
		progressMu.Lock()
		// 进度事件节流，避免高频重渲染
		if now.Sub(lastEmit) < 150*time.Millisecond && (total <= 0 || downloaded < total) {
			progressMu.Unlock()
			return
		}
		elapsed := now.Sub(lastAt).Seconds()
		rate := 0.0
		if elapsed > 0 {
			rate = float64(downloaded-lastBytes) / elapsed
		}
		lastBytes, lastAt, lastEmit = downloaded, now, now
		progressMu.Unlock()

		percent := 0.0
		if total > 0 {
			percent = float64(downloaded) / float64(total) * 100
		}
		events.UpdateEventEvent.Broadcast(model.UpdateEvent{
			Type: "progress",
			Payload: &model.UpdatePayload{
				Percent:        percent,
				Transferred:    downloaded,
				Total:          total,
				BytesPerSecond: rate,
			},
		})
	})
	if err != nil {
		s.emitError(err.Error())
		return nil
	}

	s.mu.Lock()
	s.downloaded = true
	s.mu.Unlock()
	events.UpdateEventEvent.Broadcast(model.UpdateEvent{
		Type:    "downloaded",
		Payload: &model.UpdatePayload{Version: update.Version},
	})
	return nil
}

// Install 重启到新版本（新版本文件已由 Download 替换，重启后生效）。
func (s *UpdateService) Install() error {
	s.mu.Lock()
	ready := s.downloaded
	s.mu.Unlock()
	if !ready {
		s.emitError("更新尚未下载完成，无法安装")
		return nil
	}
	mygo.App.Relaunch()
	return nil
}

// emitError 广播更新错误。
func (s *UpdateService) emitError(message string) {
	events.UpdateEventEvent.Broadcast(model.UpdateEvent{
		Type:    "error",
		Payload: &model.UpdatePayload{Message: message},
	})
}
