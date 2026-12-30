package services

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"zharchiver/models"
	"zharchiver/utils"
)

func CreateBackupZip(w io.Writer, db *sql.DB) error {
	// 在打包之前强制执行 WAL Checkpoint，将缓存写入主文件，保证备份的完整性
	_, _ = db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")

	zw := zip.NewWriter(w)
	defer zw.Close()

	if err := addFileToZip(zw, "db/zharchiver.db", "zharchiver.db"); err != nil {
		return err
	}

	err := filepath.Walk("storage/images", func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			return nil
		}
		return addFileToZip(zw, path, path)
	})
	if err != nil {
		return err
	}
	return nil
}

func addFileToZip(zw *zip.Writer, srcPath, zipPath string) error {
	fileToZip, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer fileToZip.Close()

	info, err := fileToZip.Stat()
	if err != nil {
		return err
	}
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = filepath.ToSlash(zipPath)
	header.Method = zip.Deflate

	writer, err := zw.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(writer, fileToZip)
	return err
}

func StartTelegramAutoBackup(db *sql.DB) {
	ticker := time.NewTicker(1 * time.Minute)
	go func() {
		for range ticker.C {
			token := models.GetSetting(db, "telegram_bot_token")
			chatID := models.GetSetting(db, "telegram_chat_id")
			backupEnabled := models.GetSetting(db, "telegram_backup_enabled")
			backupTime := models.GetSetting(db, "telegram_backup_time") // Format: HH:MM

			if backupEnabled != "true" || token == "" || chatID == "" || backupTime == "" {
				continue
			}

			now := time.Now()
			if fmt.Sprintf("%02d:%02d", now.Hour(), now.Minute()) == backupTime {
				lastBackup := models.GetSetting(db, "telegram_last_backup")
				todayStr := now.Format("2006-01-02")
				if lastBackup == todayStr {
					continue
				}

				utils.BroadcastLog("INFO", "触发定时任务：开始生成自动备份...")
				if err := SendBackupToTelegram(db, token, chatID, "zharchiver_backup_"+todayStr+".zip"); err == nil {
					models.SetSetting(db, "telegram_last_backup", todayStr)
					utils.BroadcastLog("INFO", "自动备份已成功发送至 Telegram")
				} else {
					utils.BroadcastLog("ERROR", "自动备份失败："+err.Error())
				}
			}
		}
	}()
}

func SendBackupToTelegram(db *sql.DB, token, chatID, filename string) error {
	tmpFile, err := os.CreateTemp("", "zharchiver-backup-*.zip")
	if err != nil {
		return fmt.Errorf("创建临时备份文件失败: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if err := CreateBackupZip(tmpFile, db); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("创建备份压缩包失败: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("关闭临时备份文件失败: %w", err)
	}

	return SendDocumentFileToTelegram(db, token, chatID, tmpPath, filename)
}

func SendDocumentFileToTelegram(db *sql.DB, token, chatID, filePath, filename string) error {
	apiEndpoint := models.GetTelegramAPIEndpoint(db)
	url := fmt.Sprintf("%s/bot%s/sendDocument", apiEndpoint, token)

	sm := NewStreamingMultipart()
	defer sm.Close()

	if err := sm.WriteField("chat_id", chatID); err != nil {
		return err
	}
	if err := sm.AddFile("document", filename, filePath); err != nil {
		return err
	}
	bodyReader, contentType, contentLength, err := sm.Finish()
	if err != nil {
		return err
	}

	req, err := http.NewRequest("POST", url, bodyReader)
	if err != nil {
		return err
	}
	req.ContentLength = contentLength
	req.Header.Set("Content-Type", contentType)

	resp, err := tgUploadClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("status %d: %s", resp.StatusCode, string(respBody))
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

func SendDocumentToTelegramWithErr(db *sql.DB, token, chatID string, data []byte, filename string) error {
	apiEndpoint := models.GetTelegramAPIEndpoint(db)
	if apiEndpoint == "" {
		apiEndpoint = "https://api.telegram.org"
	}
	url := fmt.Sprintf("%s/bot%s/sendDocument", apiEndpoint, token)
	
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	w.WriteField("chat_id", chatID)
	fw, err := w.CreateFormFile("document", filename)
	if err != nil {
		return err
	}
	fw.Write(data)
	w.Close()
	
	req, err := http.NewRequest("POST", url, &b)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := tgUploadClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("status %d: %s", resp.StatusCode, string(respBody))
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}
