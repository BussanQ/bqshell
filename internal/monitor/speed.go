package monitor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// SpeedResult reports payload bytes per second within the selected SSH
// connection. Each elapsed time includes exec and final acknowledgment.
type SpeedResult struct {
	Bytes      int64   `json:"bytes"`
	Upload     float64 `json:"upload"`
	Download   float64 `json:"download"`
	UploadMS   int64   `json:"uploadMs"`
	DownloadMS int64   `json:"downloadMs"`
}

const (
	speedBytes  = 4 << 20
	uploadCmd   = shellEnv + "wc -c"
	downloadCmd = shellEnv + "dd if=/dev/zero bs=65536 count=64 2>/dev/null"
)

// SpeedTest uses two sequential exec channels. Both directions are generated
// in memory and discarded; no file or test daemon is placed on either host.
// Only an explicit request should call this method; Sample never does so.
func (m *Monitor) SpeedTest(ctx context.Context) (SpeedResult, error) {
	if m.client == nil {
		return SpeedResult{}, errors.New("速度测试需要 SSH 连接")
	}
	if !m.testingSpeed.CompareAndSwap(false, true) {
		return SpeedResult{}, errors.New("此连接已有速度测试正在执行")
	}
	defer m.testingSpeed.Store(false)
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	up, err := withSession(ctx, m, measureUpload)
	if err != nil {
		return SpeedResult{}, fmt.Errorf("上传测速失败: %w", err)
	}
	down, err := withSession(ctx, m, measureDownload)
	if err != nil {
		return SpeedResult{}, fmt.Errorf("下载测速失败: %w", err)
	}
	return SpeedResult{
		Bytes: speedBytes, Upload: speedBytes / up.Seconds(), Download: speedBytes / down.Seconds(),
		UploadMS: up.Milliseconds(), DownloadMS: down.Milliseconds(),
	}, nil
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func measureUpload(session *ssh.Session) (time.Duration, error) {
	var stdout output
	session.Stdin = io.LimitReader(zeroReader{}, speedBytes)
	session.Stdout = &stdout
	start := time.Now()
	err := session.Run(uploadCmd)
	elapsed := time.Since(start)
	count, err := stdout.result(err)
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(count) != strconv.Itoa(speedBytes) || elapsed <= 0 {
		return 0, errors.New("未确认完整的 4 MiB 上传")
	}
	return elapsed, nil
}

type byteCount int64

func (n *byteCount) Write(p []byte) (int, error) {
	*n += byteCount(len(p))
	return len(p), nil
}

func measureDownload(session *ssh.Session) (time.Duration, error) {
	var size byteCount
	session.Stdout = &size
	start := time.Now()
	err := session.Run(downloadCmd)
	elapsed := time.Since(start)
	if err != nil {
		return 0, err
	}
	if size != speedBytes || elapsed <= 0 {
		return 0, errors.New("未收到完整的 4 MiB 下载")
	}
	return elapsed, nil
}
