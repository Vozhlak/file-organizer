package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const UNIT = 1024

var DefaultRules = map[string]string{
	".jpg":  "Images",
	".jpeg": "Images",
	".png":  "Images",
	".pdf":  "Documents",
	".doc":  "Documents",
	".docx": "Documents",
	".txt":  "Documents",
	".mp3":  "Music",
	".wav":  "Music",
	".mp4":  "Video",
	".avi":  "Video",
	".zip":  "Archives",
	".rar":  "Archives",
}

type FileStats struct {
	Count     int
	TotalSize int64
}

type FileOrganizer struct {
	sourceDir      string
	rulesMap       map[string]string
	processedFiles int
	logger         *log.Logger
	statistics     map[string]*FileStats
}

// makeUniqueTargetPath возвращает путь к файлу в targetDir с уникальным именем.
// Если файл уже существует, добавляет суффикс вида _2184-03-15_15-04-05.
func makeUniqueTargetPath(targetDir, fileName string) (string, error) {
	candidate := filepath.Join(targetDir, fileName)

	if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
		return candidate, nil
	} else if err != nil {
		return "", err
	}

	ext := filepath.Ext(fileName)
	nameWithoutExt := strings.TrimSuffix(fileName, ext)
	timeStamp := time.Now().Format("2006-01-02_15-04-05")
	uniqueName := fmt.Sprintf("%s_%s%s", nameWithoutExt, timeStamp, ext)

	return filepath.Join(targetDir, uniqueName), nil
}

// copyFile копирует src → dst
func copyFile(src, dst string) error {
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer srcFile.Close()

	dstFile, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer dstFile.Close()

	_, err = io.Copy(dstFile, srcFile)
	if err != nil {
		return err
	}

	return dstFile.Sync()
}

// isCrossDeviceError проверяет ошибку EXDEV (Unix: cross-device link)
func isCrossDeviceError(err error) bool {
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) {
		return errors.Is(linkErr.Err, syscall.EXDEV)
	}
	return false
}

// formatFileSize конвертирует размер в байтах в человеко читаемый формат
func formatFileSize(bytes int64) string {
	if bytes == 0 {
		return "0 B"
	}

	sizes := []string{"B", "KB", "MB", "GB", "TB"}
	size := float64(bytes)
	i := 0
	for size >= UNIT && i < len(sizes)-1 {
		size /= UNIT
		i++
	}

	if i == 0 {
		return fmt.Sprintf("%.0f %s", size, sizes[i])
	}

	return fmt.Sprintf("%.1f %s", size, sizes[i])
}

func NewFileOrganizer(sourceDir string, logOutput *os.File) *FileOrganizer {
	return &FileOrganizer{
		sourceDir:      sourceDir,
		rulesMap:       DefaultRules,
		processedFiles: 0,
		logger:         log.New(logOutput, "", log.Ldate|log.Ltime),
		statistics:     make(map[string]*FileStats),
	}
}

func (fo *FileOrganizer) logSuccess(message string) {
	fo.logger.Printf("[SUCCESS] %s", message)
}

func (fo *FileOrganizer) logError(message string) {
	fo.logger.Printf("[ERROR] %s", message)
}

func (fo *FileOrganizer) moveFile(sourcePath, targetDir string) error {
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return fmt.Errorf(`не удалось создать директорию "%q": %v`, targetDir, err)
	}

	fileName := filepath.Base(sourcePath)
	targetPath, err := makeUniqueTargetPath(targetDir, fileName)
	if err != nil {
		return fmt.Errorf("не удалось сгенерировать уникальное имя для %q: %v", fileName, err)
	}

	if err := os.Rename(sourcePath, targetPath); err == nil {
		fo.logSuccess(fmt.Sprintf("Файл %q перемещён в директорию %q", filepath.Base(targetPath), filepath.Dir(targetPath)))
		return nil
	} else if errors.Is(err, os.ErrInvalid) || isCrossDeviceError(err) {
		if copyErr := copyFile(sourcePath, targetPath); copyErr != nil {
			return fmt.Errorf("не удалось скопировать файл %q -> %q: %w", sourcePath, targetPath, copyErr)
		}

		if rmErr := os.Remove(sourcePath); rmErr != nil {
			// Откатываем копию
			if rollbackErr := os.Remove(targetPath); rollbackErr != nil {
				return fmt.Errorf("оригинал %q не удалён, и откат копии %q тоже не удался: удаление=%v, откат=%v",
					sourcePath, targetPath, rmErr, rollbackErr)
			}
			return fmt.Errorf("оригинал %q не удалён после копирования; копия откачена", sourcePath)
		}

		fo.logSuccess(fmt.Sprintf("Файл %q скопирован и оригинал удалён → перемещён в %q", filepath.Base(targetPath), filepath.Dir(targetPath)))
		return nil
	} else {
		return fmt.Errorf("не удалось переместить файл %q → %q: %w", sourcePath, targetPath, err)
	}
}

func (fo *FileOrganizer) UpdateStats(category string, fileSize int64) {
	if _, exists := fo.statistics[category]; !exists {
		fo.statistics[category] = &FileStats{
			Count:     0,
			TotalSize: 0,
		}
	}

	fo.statistics[category].Count += 1
	fo.statistics[category].TotalSize += fileSize
}

// PrintReport выводит подробный отчёт о перемещении файлов
func (fo *FileOrganizer) PrintReport() {
	if len(fo.statistics) == 0 {
		fmt.Println("Нет обработанных файлов для отображения статистики")
		return
	}

	totalSize := int64(0)
	for _, stats := range fo.statistics {
		totalSize += stats.TotalSize
	}

	fmt.Printf("=== Отчет о перемещении файлов ===\n\n")
	fmt.Printf("Всего обработано файлов: %d\n", fo.processedFiles)
	fmt.Printf("Общий размер: %s\n", formatFileSize(totalSize))
	fmt.Println()
	fmt.Println("Статистика по категориям:")

	for category, stats := range fo.statistics {
		if stats.Count > 0 {
			fmt.Printf("%s:\n", category)
			fmt.Printf("  - Количество файлов: %d\n", stats.Count)
			fmt.Printf("  - Общий размер: %s\n", formatFileSize(stats.TotalSize))
		}
	}
	fmt.Println()
}

func (fo *FileOrganizer) Organize() error {
	var errOverall error

	err := filepath.Walk(fo.sourceDir, func(path string, info fs.FileInfo, err error) error {
		if err != nil {
			fo.logError(fmt.Sprintf("Ошибка при обходе пути %q: %v", path, err))
			return nil
		}

		if path == fo.sourceDir {
			return nil
		}

		if info.IsDir() {
			dirName := info.Name()

			for _, targetDir := range fo.rulesMap {
				if targetDir == dirName {
					return filepath.SkipDir
				}
			}

			return nil
		}

		ext := filepath.Ext(info.Name())
		targetDirectory, exists := fo.rulesMap[ext]

		if !exists {
			fo.logError(fmt.Sprintf("Нет правила для расширения %s файла %s", ext, path))
			return nil
		}

		fileSize := info.Size()
		targetPath := filepath.Join(fo.sourceDir, targetDirectory)

		if err = fo.moveFile(path, targetPath); err != nil {
			fo.logError(fmt.Sprintf("Не удалось переместить файл %s: %v", path, err))
			errOverall = err
			return nil
		}

		fo.UpdateStats(targetDirectory, fileSize)
		fo.processedFiles++

		return nil
	})

	if err != nil {
		fo.logError(fmt.Sprintf("Ошибка при обходе директории %q: %v", fo.sourceDir, err))
		if errOverall == nil {
			errOverall = err
		}
	}

	return errOverall
}

func main() {
	fmt.Println("📁 Файловый организатор")
	fmt.Println("======================")
	fmt.Println("Эта программа автоматически сортирует файлы по категориям:")
	fmt.Println("• Документы (.pdf, .doc, .docx, .txt)")
	fmt.Println("• Изображения (.jpg, .jpeg, .png)")
	fmt.Println("• Музыка (.mp3, .wav)")
	fmt.Println("• Видео (.mp4, .avi)")
	fmt.Println("• Архивы (.zip, .rar)")
	fmt.Println()

	sourceDir := askForDirectory()
	if sourceDir == "" {
		fmt.Println("❌ Отмена операции.")
		return
	}

	const logFileName = "organizer.log"
	logFile, err := os.OpenFile(logFileName, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0666)
	if err != nil {
		log.Fatalf("❌ Не удалось создать файл логов %s: %v", logFileName, err)
	}
	defer func() {
		if err := logFile.Close(); err != nil {
			log.Printf("⚠️  Не удалось закрыть файл логов: %v", err)
		}
	}()

	fmt.Printf("🚀 Начинаем организацию файлов в директории: %s\n", sourceDir)
	fmt.Println("Пожалуйста, подождите...")

	fileOrganizer := NewFileOrganizer("generated_files", logFile)

	if err = fileOrganizer.Organize(); err != nil {
		fmt.Printf("❌ Произошла ошибка при организации файлов: %v\n", err)
		fmt.Println("Подробности записаны в файл organizer.log")
		return
	}

	fmt.Printf("✅ Все файлы успешно организованы!\n\n")
	fileOrganizer.PrintReport()

	fmt.Println("📋 Подробный лог операций сохранён в файле: organizer.log")
}

// askForDirectory запрашивает у пользователя путь к директории
// Если пользователь не вводит ничего, используется текущая директория
func askForDirectory() string {
	reader := bufio.NewReader(os.Stdin)

	for {
		currentDir, err := os.Getwd()
		if err != nil {
			currentDir = "."
		}

		fmt.Printf("Текущая рабочая директория: %s\n", currentDir)
		fmt.Print("📂 Введите путь к директории для организации файлов (Enter для текущей директории): ")

		input, err := reader.ReadString('\n')
		if err != nil {
			fmt.Printf("❌ Ошибка чтения ввода: %v\n", err)
			return ""
		}

		path := strings.TrimSpace(input)

		if path == "" {
			path = currentDir
			fmt.Printf("Используется текущая директория: %s\n", path)
		}

		if info, err := os.Stat(path); err != nil {
			if os.IsNotExist(err) {
				fmt.Printf("❌ Директория не существует: %s\n", path)
				fmt.Println("Пожалуйста, проверьте путь и попробуйте снова.")
				continue
			}
			fmt.Printf("❌ Ошибка при доступе к директории: %v\n", err)
			continue
		} else if !info.IsDir() {
			fmt.Printf("❌ Указанный путь не является директорией: %s\n", path)
			continue
		}

		files, err := os.ReadDir(path)
		if err != nil {
			fmt.Printf("❌ Не удалось прочитать содержимое директории: %v\n", err)
			continue
		}

		fileCount := 0
		for _, file := range files {
			if !file.IsDir() {
				fileCount++
			}
		}

		if fileCount == 0 {
			fmt.Printf("⚠️  В директории %s нет файлов для организации.\n", path)
			fmt.Print("Продолжить всё равно? (y/N): ")

			confirm, _ := reader.ReadString('\n')
			if strings.ToLower(strings.TrimSpace(confirm)) != "y" {
				continue
			}
		}

		return path
	}
}
