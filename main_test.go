package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// ==================== UNIT TESTS ====================

func TestFormatFileSize(t *testing.T) {
	tests := []struct {
		bytes    int64
		expected string
	}{
		{0, "0 B"},
		{1, "1 B"},
		{1023, "1023 B"},
		{1024, "1.0 KB"},
		{1024 * 1024, "1.0 MB"},
		{1536, "1.5 KB"},
		{1572864, "1.5 MB"}, // 1.5 * 1024 * 1024
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("bytes_%d", tt.bytes), func(t *testing.T) {
			result := formatFileSize(tt.bytes)
			if result != tt.expected {
				t.Errorf("formatFileSize(%d) = %q, want %q", tt.bytes, result, tt.expected)
			}
		})
	}
}

func TestMakeUniqueTargetPath(t *testing.T) {
	// Создаём временную директорию
	tempDir := t.TempDir()

	// Создаём существующий файл
	existingFile := filepath.Join(tempDir, "test.txt")
	err := os.WriteFile(existingFile, []byte("content"), 0644)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name         string
		targetDir    string
		fileName     string
		expectExists bool
	}{
		{"non_existing_file", tempDir, "newfile.txt", false},
		{"existing_file", tempDir, "test.txt", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := makeUniqueTargetPath(tt.targetDir, tt.fileName)
			if err != nil {
				t.Fatalf("makeUniqueTargetPath failed: %v", err)
			}

			if tt.expectExists {
				// Проверяем, что файл с новым именем не существует (пока)
				if _, err := os.Stat(result); err == nil {
					t.Error("expected new filename to not exist yet")
				}
				// Проверяем формат имени
				if !strings.Contains(filepath.Base(result), "_20") {
					t.Errorf("expected timestamp in filename, got %s", result)
				}
			} else {
				// Должен вернуть оригинальное имя
				expected := filepath.Join(tt.targetDir, tt.fileName)
				if result != expected {
					t.Errorf("expected %s, got %s", expected, result)
				}
			}
		})
	}
}

func TestCopyFile(t *testing.T) {
	tempDir := t.TempDir()
	srcFile := filepath.Join(tempDir, "source.txt")
	dstFile := filepath.Join(tempDir, "dest.txt")

	// Создаём исходный файл
	content := "test content for copy"
	err := os.WriteFile(srcFile, []byte(content), 0644)
	if err != nil {
		t.Fatal(err)
	}

	// Копируем
	err = copyFile(srcFile, dstFile)
	if err != nil {
		t.Fatalf("copyFile failed: %v", err)
	}

	// Проверяем содержимое
	copiedContent, err := os.ReadFile(dstFile)
	if err != nil {
		t.Fatal(err)
	}

	if string(copiedContent) != content {
		t.Errorf("copied content mismatch: expected %q, got %q", content, string(copiedContent))
	}

	// Проверяем размеры
	srcInfo, _ := os.Stat(srcFile)
	dstInfo, _ := os.Stat(dstFile)
	if srcInfo.Size() != dstInfo.Size() {
		t.Errorf("file sizes don't match: src=%d, dst=%d", srcInfo.Size(), dstInfo.Size())
	}
}

// ==================== INTEGRATION TESTS ====================

func TestFileOrganizer_UpdateStats(t *testing.T) {
	// Создаём временный файл для логов
	logFile, err := os.CreateTemp("", "test_*.log")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(logFile.Name())
	defer logFile.Close()

	fo := NewFileOrganizer(t.TempDir(), logFile)

	// Тестируем обновление статистики
	fo.UpdateStats("Documents", 1024)
	fo.UpdateStats("Documents", 2048)
	fo.UpdateStats("Images", 512)

	if fo.statistics["Documents"].Count != 2 {
		t.Errorf("expected Documents count=2, got %d", fo.statistics["Documents"].Count)
	}
	if fo.statistics["Documents"].TotalSize != 3072 {
		t.Errorf("expected Documents size=3072, got %d", fo.statistics["Documents"].TotalSize)
	}
	if fo.statistics["Images"].Count != 1 {
		t.Errorf("expected Images count=1, got %d", fo.statistics["Images"].Count)
	}
	if fo.statistics["Images"].TotalSize != 512 {
		t.Errorf("expected Images size=512, got %d", fo.statistics["Images"].TotalSize)
	}
}

func TestFileOrganizer_Organize(t *testing.T) {
	tempDir := t.TempDir()

	// Создаём тестовые файлы
	testFiles := []struct {
		name string
		ext  string
		size int
	}{
		{"report1.pdf", ".pdf", 1000},
		{"photo1.jpg", ".jpg", 2000},
		{"music1.mp3", ".mp3", 3000},
		{"video1.mp4", ".mp4", 4000},
		{"archive1.zip", ".zip", 5000},
		{"unknown.xyz", ".xyz", 100}, // неизвестное расширение
	}

	for _, tf := range testFiles {
		content := make([]byte, tf.size)
		err := os.WriteFile(filepath.Join(tempDir, tf.name), content, 0644)
		if err != nil {
			t.Fatal(err)
		}
	}

	// Создаём лог-файл
	logFile, err := os.CreateTemp("", "organizer_*.log")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(logFile.Name())
	defer logFile.Close()

	// Запускаем организатор
	fo := NewFileOrganizer(tempDir, logFile)
	err = fo.Organize()
	if err != nil {
		t.Fatalf("Organize failed: %v", err)
	}

	// Проверяем структуру директорий
	expectedDirs := []string{"Documents", "Images", "Music", "Video", "Archives"}
	for _, dir := range expectedDirs {
		dirPath := filepath.Join(tempDir, dir)
		if _, err := os.Stat(dirPath); os.IsNotExist(err) {
			t.Errorf("expected directory %s to exist", dir)
		}
	}

	// Проверяем, что файлы переместились
	checkFileExists(t, tempDir, "Documents", "report1.pdf")
	checkFileExists(t, tempDir, "Images", "photo1.jpg")
	checkFileExists(t, tempDir, "Music", "music1.mp3")
	checkFileExists(t, tempDir, "Video", "video1.mp4")
	checkFileExists(t, tempDir, "Archives", "archive1.zip")

	// Проверяем, что неизвестный файл остался на месте
	unknownPath := filepath.Join(tempDir, "unknown.xyz")
	if _, err := os.Stat(unknownPath); os.IsNotExist(err) {
		t.Error("unknown file should remain in source directory")
	}

	// Проверяем статистику
	if fo.processedFiles != 5 { // 5 известных файлов
		t.Errorf("expected 5 processed files, got %d", fo.processedFiles)
	}

	expectedStats := map[string]struct {
		count int
		size  int64
	}{
		"Documents": {1, 1000},
		"Images":    {1, 2000},
		"Music":     {1, 3000},
		"Video":     {1, 4000},
		"Archives":  {1, 5000},
	}

	for category, expected := range expectedStats {
		if stats, exists := fo.statistics[category]; exists {
			if stats.Count != expected.count {
				t.Errorf("category %s: expected count %d, got %d", category, expected.count, stats.Count)
			}
			if stats.TotalSize != expected.size {
				t.Errorf("category %s: expected size %d, got %d", category, expected.size, stats.TotalSize)
			}
		} else {
			t.Errorf("category %s not found in statistics", category)
		}
	}
}

func TestFileOrganizer_Organize_WithConflicts(t *testing.T) {
	tempDir := t.TempDir()

	// Создаём исходный файл
	originalFile := filepath.Join(tempDir, "report.txt")
	err := os.WriteFile(originalFile, []byte("original"), 0644)
	if err != nil {
		t.Fatal(err)
	}

	// Создаём целевую директорию и файл с таким же именем
	docDir := filepath.Join(tempDir, "Documents")
	err = os.MkdirAll(docDir, 0755)
	if err != nil {
		t.Fatal(err)
	}

	conflictFile := filepath.Join(docDir, "report.txt")
	err = os.WriteFile(conflictFile, []byte("conflict"), 0644)
	if err != nil {
		t.Fatal(err)
	}

	// Запускаем организатор
	logFile, err := os.CreateTemp("", "organizer_*.log")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(logFile.Name())
	defer logFile.Close()

	fo := NewFileOrganizer(tempDir, logFile)
	err = fo.Organize()
	if err != nil {
		t.Fatalf("Organize failed: %v", err)
	}

	// Проверяем, что original файл переместился с уникальным именем
	originalExists, _ := os.Stat(originalFile)
	if originalExists == nil {
		// Исходный файл должен быть перемещён
		// Ищем файл с timestamp в имени
		files, err := os.ReadDir(docDir)
		if err != nil {
			t.Fatal(err)
		}

		foundConflictResolved := false
		for _, file := range files {
			if file.Name() != "report.txt" && strings.Contains(file.Name(), "report_") {
				foundConflictResolved = true
				break
			}
		}

		if !foundConflictResolved {
			t.Error("expected conflict resolution with timestamped filename")
		}
	}
}

// ==================== HELPER FUNCTIONS ====================

func checkFileExists(t *testing.T, baseDir, subDir, filename string) {
	t.Helper()
	filePath := filepath.Join(baseDir, subDir, filename)
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		t.Errorf("expected file %s to exist in %s", filename, subDir)
	}
}

// ==================== MOCK TESTS FOR EDGE CASES ====================

func TestIsCrossDeviceError(t *testing.T) {
	// Тест для системной ошибки EXDEV
	// На большинстве систем эту ошибку сложно воспроизвести,
	// но мы можем проверить логику

	// Создаём mock ошибку с EXDEV
	err := &os.LinkError{
		Err: syscall.EXDEV,
	}

	if !isCrossDeviceError(err) {
		t.Error("expected EXDEV error to be detected as cross-device")
	}

	// Тест с обычной ошибкой
	normalErr := errors.New("normal error")
	if isCrossDeviceError(normalErr) {
		t.Error("expected normal error not to be detected as cross-device")
	}
}

// ==================== END-TO-END TEST ====================

func TestEndToEnd_WithRealScenario(t *testing.T) {
	tempDir := t.TempDir()

	// Создаём сложную структуру файлов
	filesToCreate := map[string]int64{
		"document1.pdf":  1024,
		"document2.docx": 2048,
		"image1.png":     4096,
		"image2.jpg":     8192,
		"song.mp3":       16384,
		"movie.mp4":      32768,
		"data.zip":       65536,
		"readme.txt":     128,
		"unknown.exe":    256, // должен остаться
	}

	for filename, size := range filesToCreate {
		content := make([]byte, size)
		err := os.WriteFile(filepath.Join(tempDir, filename), content, 0644)
		if err != nil {
			t.Fatal(err)
		}
	}

	logFile, err := os.CreateTemp("", "e2e_*.log")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(logFile.Name())
	defer logFile.Close()

	fo := NewFileOrganizer(tempDir, logFile)
	err = fo.Organize()
	if err != nil {
		t.Fatalf("End-to-end test failed: %v", err)
	}

	// Проверяем итоговую статистику
	if fo.processedFiles != 8 { // все кроме unknown.exe
		t.Errorf("expected 8 processed files, got %d", fo.processedFiles)
	}

	totalSize := int64(0)
	for _, stats := range fo.statistics {
		totalSize += stats.TotalSize
	}

	expectedTotal := int64(1024 + 2048 + 4096 + 8192 + 16384 + 32768 + 65536 + 128)
	if totalSize != expectedTotal {
		t.Errorf("expected total size %d, got %d", expectedTotal, totalSize)
	}

	// Проверяем отчёт (просто убеждаемся, что не падает)
	// Захватываем stdout для проверки
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	fo.PrintReport()

	w.Close()
	os.Stdout = old

	var buf strings.Builder
	io.Copy(&buf, r)

	output := buf.String()
	if !strings.Contains(output, "=== Отчет о перемещении файлов ===") {
		t.Error("PrintReport did not produce expected output")
	}

	if !strings.Contains(output, "Всего обработано файлов: 8") {
		t.Error("PrintReport did not show correct file count")
	}
}
