package storage

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// ScannedFile egy helyi mappából beolvasott fájl adatai.
type ScannedFile struct {
	FullPath     string
	RelativePath string
	Size         int64
}

// ScanFolder rekurzívan bejár egy mappát, és visszaadja a fájlokat a mappa nevével kezdődő relatív útvonallal.
func ScanFolder(rootDir string) ([]ScannedFile, int64, error) {
	info, err := os.Stat(rootDir)
	if err != nil || !info.IsDir() {
		return nil, 0, errors.New("a kiválasztott mappa nem elérhető")
	}

	rootName := filepath.Base(rootDir)
	var files []ScannedFile
	var total int64

	err = filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		nameLower := strings.ToLower(d.Name())
		if nameLower == "desktop.ini" || nameLower == "thumbs.db" || nameLower == ".ds_store" {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			return nil
		}
		relWithRoot := filepath.ToSlash(filepath.Join(rootName, rel))
		files = append(files, ScannedFile{
			FullPath:     path,
			RelativePath: relWithRoot,
			Size:         fi.Size(),
		})
		total += fi.Size()
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return files, total, nil
}

// SanitizeRelativePath megtisztítja a kliens által küldött relatív fájlútvonalat,
// megakadályozva a célmappából való kilépést (path traversal).
func SanitizeRelativePath(rel string) (string, error) {
	rel = strings.ReplaceAll(rel, "\\", "/")
	rel = strings.TrimSpace(rel)
	rel = strings.TrimLeft(rel, "/")
	if rel == "" {
		return "", errors.New("üres fájlnév")
	}

	parts := strings.Split(rel, "/")
	cleaned := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			return "", errors.New("érvénytelen útvonal (..)")
		}
		part = sanitizeFilenamePart(part)
		if part == "" {
			continue
		}
		cleaned = append(cleaned, part)
	}
	if len(cleaned) == 0 {
		return "", errors.New("érvénytelen fájlnév")
	}
	return filepath.Join(cleaned...), nil
}

func sanitizeFilenamePart(name string) string {
	// Windows alatt tiltott karakterek cseréje.
	replacer := strings.NewReplacer(
		"<", "_",
		">", "_",
		":", "_",
		"\"", "_",
		"|", "_",
		"?", "_",
		"*", "_",
	)
	name = replacer.Replace(name)
	name = strings.TrimRight(name, ". ")
	return name
}

// UniqueDestinationPath létrehozza a szükséges almappákat, és ha a fájl már létezik,
// automatikusan sorszámozott nevet ad neki (pl. dokumentum (1).pdf).
func UniqueDestinationPath(baseDir, relPath string) (string, string, error) {
	cleanRel, err := SanitizeRelativePath(relPath)
	if err != nil {
		return "", "", err
	}

	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", "", err
	}

	fullPath := filepath.Join(absBase, cleanRel)
	if !isSubPath(absBase, fullPath) {
		return "", "", errors.New("a célútvonal kívül esik a mentési mappán")
	}

	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return "", "", fmt.Errorf("a célmappa nem hozható létre: %w", err)
	}

	if _, err := os.Stat(fullPath); os.IsNotExist(err) {
		return fullPath, cleanRel, nil
	}

	dir := filepath.Dir(fullPath)
	ext := filepath.Ext(fullPath)
	stem := strings.TrimSuffix(filepath.Base(fullPath), ext)

	for i := 1; i < 10000; i++ {
		candidateName := fmt.Sprintf("%s (%d)%s", stem, i, ext)
		candidate := filepath.Join(dir, candidateName)
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			relCandidate, _ := filepath.Rel(absBase, candidate)
			return candidate, relCandidate, nil
		}
	}

	return "", "", errors.New("nem sikerült egyedi fájlnevet generálni")
}

func isSubPath(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// SaveStreamToFile közvetlenül lemezre streameli a beérkező adatfolyamot,
// hiba esetén pedig törli a félkész fájlt.
func SaveStreamToFile(dstPath string, r io.Reader) (int64, error) {
	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
	if err != nil {
		return 0, err
	}

	written, copyErr := io.Copy(f, r)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(dstPath)
		return written, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return written, closeErr
	}
	return written, nil
}

// OpenInExplorer megnyitja a megadott mappát a rendszer fájlkezelőjében.
func OpenInExplorer(dir string) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("nincs megadva mappa")
	}
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	switch runtime.GOOS {
	case "windows":
		return openFolderNative(dir)
	case "darwin":
		return exec.Command("open", dir).Start()
	default:
		return exec.Command("xdg-open", dir).Start()
	}
}

// PickFolderDialog Windows alatt megnyitja a natív mappaválasztó ablakot.
func PickFolderDialog(initialDir string) (string, error) {
	if runtime.GOOS != "windows" {
		return "", errors.New("a natív mappaválasztó csak Windows alatt érhető el")
	}

	escaped := strings.ReplaceAll(initialDir, "'", "''")
	script := fmt.Sprintf(`
Add-Type -AssemblyName System.Windows.Forms
$owner = New-Object System.Windows.Forms.Form
$owner.TopMost = $true
$owner.StartPosition = 'CenterScreen'
$owner.Opacity = 0
$owner.ShowInTaskbar = $false
$owner.Show()
$dialog = New-Object System.Windows.Forms.FolderBrowserDialog
$dialog.Description = 'Válassz ki egy mappát'
$dialog.ShowNewFolderButton = $true
if (Test-Path '%s') { $dialog.SelectedPath = '%s' }
$res = $dialog.ShowDialog($owner)
$owner.Close()
if ($res -eq [System.Windows.Forms.DialogResult]::OK) {
    [Console]::OutputEncoding = [System.Text.Encoding]::UTF8
    Write-Output $dialog.SelectedPath
}
`, escaped, escaped)

	cmd := exec.Command("powershell.exe", "-NoProfile", "-WindowStyle", "Hidden", "-STA", "-Command", script)
	hideCmdWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	selected := strings.TrimSpace(string(out))
	return selected, nil
}
