// Package minio 提供 MinIO 文件传输功能
package minio

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"remote-manager/pkg/config"
)

// Client MinIO 客户端封装
type Client struct {
	client *minio.Client
	cfg    config.MinIOConfig
	mu     sync.Mutex
}

// NewClient 创建 MinIO 客户端
func NewClient(cfg config.MinIOConfig) (*Client, error) {
	client, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: cfg.UseSSL,
	})
	if err != nil {
		return nil, fmt.Errorf("MinIO init failed: %v", err)
	}
	return &Client{client: client, cfg: cfg}, nil
}

// EnsureBucket 确保 bucket 存在
func (c *Client) EnsureBucket(ctx context.Context) error {
	exists, err := c.client.BucketExists(ctx, c.cfg.Bucket)
	if err != nil {
		return fmt.Errorf("check bucket failed: %v", err)
	}
	if !exists {
		err = c.client.MakeBucket(ctx, c.cfg.Bucket, minio.MakeBucketOptions{})
		if err != nil {
			return fmt.Errorf("create bucket failed: %v", err)
		}
		fmt.Printf("Created bucket: %s\n", c.cfg.Bucket)
	}
	return nil
}

// ProgressReader 带进度的 Reader
type ProgressReader struct {
	reader     io.Reader
	total      int64
	current    int64
	onProgress func(current, total int64)
	lastUpdate time.Time
	lastBytes  int64
}

func (pr *ProgressReader) Read(p []byte) (int, error) {
	n, err := pr.reader.Read(p)
	pr.current += int64(n)
	if pr.onProgress != nil {
		pr.onProgress(pr.current, pr.total)
	}
	return n, err
}

// UploadFile 上传文件到 MinIO（带进度）
func (c *Client) UploadFile(ctx context.Context, localPath, objectKey string, showProgress bool) error {
	file, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer file.Close()

	fileInfo, err := file.Stat()
	if err != nil {
		return err
	}

	var reader io.Reader = file
	if showProgress {
		startTime := time.Now()
		var lastUpdate time.Time
		var lastBytes int64

		reader = &ProgressReader{
			reader:     file,
			total:      fileInfo.Size(),
			lastUpdate: startTime,
			lastBytes:  0,
			onProgress: func(current, total int64) {
				now := time.Now()
				if now.Sub(lastUpdate) >= 200*time.Millisecond || current == total {
					elapsed := now.Sub(lastUpdate).Seconds()
					if elapsed > 0 {
						speed := float64(current-lastBytes) / elapsed
						printProgressWithSpeed("Uploading", current, total, speed)
						lastUpdate = now
						lastBytes = current
					}
				}
			},
		}
	}

	_, err = c.client.PutObject(ctx, c.cfg.Bucket, objectKey, reader, fileInfo.Size(), minio.PutObjectOptions{
		ContentType: "application/octet-stream",
	})
	if showProgress {
		fmt.Println() // 换行
	}
	return err
}

// UploadFromReader 从 Reader 上传到 MinIO
func (c *Client) UploadFromReader(ctx context.Context, objectKey string, reader io.Reader, size int64) error {
	_, err := c.client.PutObject(ctx, c.cfg.Bucket, objectKey, reader, size, minio.PutObjectOptions{
		ContentType: "application/octet-stream",
	})
	return err
}

// DownloadFile 从 MinIO 下载文件（带进度）
func (c *Client) DownloadFile(ctx context.Context, objectKey, localPath string, showProgress bool) error {
	// 获取对象信息
	objInfo, err := c.client.StatObject(ctx, c.cfg.Bucket, objectKey, minio.StatObjectOptions{})
	if err != nil {
		return fmt.Errorf("stat object failed: %v", err)
	}

	// 创建目录
	os.MkdirAll(filepath.Dir(localPath), 0755)

	// 下载对象
	obj, err := c.client.GetObject(ctx, c.cfg.Bucket, objectKey, minio.GetObjectOptions{})
	if err != nil {
		return err
	}
	defer obj.Close()

	// 创建本地文件
	file, err := os.Create(localPath)
	if err != nil {
		return err
	}
	defer file.Close()

	// 复制数据（带进度）
	if showProgress {
		var written int64
		startTime := time.Now()
		lastUpdate := startTime
		lastBytes := int64(0)

		buf := make([]byte, 32*1024)
		for {
			n, readErr := obj.Read(buf)
			if n > 0 {
				_, writeErr := file.Write(buf[:n])
				if writeErr != nil {
					return writeErr
				}
				written += int64(n)

				now := time.Now()
				if now.Sub(lastUpdate) >= 200*time.Millisecond || written == objInfo.Size {
					elapsed := now.Sub(lastUpdate).Seconds()
					if elapsed > 0 {
						var speed float64
						diff := written - lastBytes
						if diff > 0 {
							speed = float64(diff) / elapsed
						} else if written == objInfo.Size {
							// 完成时显示平均速率
							totalElapsed := now.Sub(startTime).Seconds()
							if totalElapsed > 0 {
								speed = float64(written) / totalElapsed
							}
						}
						printProgressWithSpeed("Downloading", written, objInfo.Size, speed)
						lastUpdate = now
						lastBytes = written
					}
				}
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				return readErr
			}
		}
		fmt.Println() // 换行
	} else {
		_, err = io.Copy(file, obj)
		if err != nil {
			return err
		}
	}

	return nil
}

// DeleteObject 删除对象
func (c *Client) DeleteObject(ctx context.Context, objectKey string) error {
	return c.client.RemoveObject(ctx, c.cfg.Bucket, objectKey, minio.RemoveObjectOptions{})
}

// DownloadToMemory 下载文件到内存
func (c *Client) DownloadToMemory(ctx context.Context, objectKey string) ([]byte, error) {
	obj, err := c.client.GetObject(ctx, c.cfg.Bucket, objectKey, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	defer obj.Close()

	return io.ReadAll(obj)
}

// GetBucket 获取 bucket 名称
func (c *Client) GetBucket() string {
	return c.cfg.Bucket
}

// GetPresignedDownloadURL 生成预签名下载 URL
func (c *Client) GetPresignedDownloadURL(ctx context.Context, objectKey string, expires time.Duration) (string, error) {
	reqParams := make(url.Values)
	presignedURL, err := c.client.PresignedGetObject(ctx, c.cfg.Bucket, objectKey, expires, reqParams)
	if err != nil {
		return "", fmt.Errorf("generate presigned URL failed: %v", err)
	}
	return presignedURL.String(), nil
}

// GetPresignedUploadURL 生成预签名上传 URL
func (c *Client) GetPresignedUploadURL(ctx context.Context, objectKey string, expires time.Duration) (string, error) {
	presignedURL, err := c.client.PresignedPutObject(ctx, c.cfg.Bucket, objectKey, expires)
	if err != nil {
		return "", fmt.Errorf("generate presigned URL failed: %v", err)
	}
	return presignedURL.String(), nil
}

// printProgress 打印进度条
func printProgress(action string, current, total int64) {
	if total <= 0 {
		return
	}
	percent := float64(current) / float64(total) * 100
	barWidth := 30
	filled := int(float64(barWidth) * float64(current) / float64(total))

	bar := ""
	for i := 0; i < barWidth; i++ {
		if i < filled {
			bar += "█"
		} else {
			bar += "░"
		}
	}

	fmt.Printf("\r  %s: %s %.1f%% (%.2f/%.2f MB)",
		action, bar, percent,
		float64(current)/1024/1024,
		float64(total)/1024/1024)
}

// printProgressWithSpeed 打印带速度的进度条
func printProgressWithSpeed(action string, current, total int64, speedBytesPerSec float64) {
	if total <= 0 {
		return
	}
	percent := float64(current) / float64(total) * 100
	barWidth := 30
	filled := int(float64(barWidth) * float64(current) / float64(total))

	bar := ""
	for i := 0; i < barWidth; i++ {
		if i < filled {
			bar += "█"
		} else {
			bar += "░"
		}
	}

	// 格式化速度显示
	speedStr := formatSpeed(speedBytesPerSec)

	// 计算预计剩余时间
	etaStr := ""
	if speedBytesPerSec > 0 && current < total {
		remaining := total - current
		etaSec := float64(remaining) / speedBytesPerSec
		etaStr = fmt.Sprintf(" ETA: %s", formatDuration(etaSec))
	}

	fmt.Printf("\r  %s: %s %.1f%% (%.2f/%.2f MB) Rate: %s%s    ",
		action, bar, percent,
		float64(current)/1024/1024,
		float64(total)/1024/1024,
		speedStr, etaStr)
}

// formatSpeed 格式化速度显示
func formatSpeed(bytesPerSec float64) string {
	if bytesPerSec >= 1024*1024 {
		return fmt.Sprintf("%.2f MB/s", bytesPerSec/1024/1024)
	} else if bytesPerSec >= 1024 {
		return fmt.Sprintf("%.2f KB/s", bytesPerSec/1024)
	}
	return fmt.Sprintf("%.0f B/s", bytesPerSec)
}

// formatDuration 格式化时间显示
func formatDuration(seconds float64) string {
	if seconds < 60 {
		return fmt.Sprintf("%.0fs", seconds)
	} else if seconds < 3600 {
		return fmt.Sprintf("%.0fm%.0fs", seconds/60, float64(int(seconds)%60))
	}
	return fmt.Sprintf("%.0fh%.0fm", seconds/3600, float64(int(seconds)%3600)/60)
}
