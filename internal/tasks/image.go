package tasks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Picture is an image as its service returned it.
type Picture struct {
	Data  []byte
	Ext   string // ".png" or ".jpg"
	Text  string // what the model wrote with it
	Usage *Usage
	USD   float64 // estimated from the usage
}

// ImageTool is what the tasks need from Nano Banana (package nanobanana).
type ImageTool interface {
	On() bool // the user turned it on and there is a key
	Login(context.Context) (string, error)
	// Generate spends the user's money. What it used comes also with an error.
	Generate(ctx context.Context, prompt string) (Picture, error)
}

// imageCost goes in the dialog, before anything is spent. The prices are in package nanobanana.
const imageCost = "COSTO: unos US$ 0,04, que Google le cobra a la cuenta de tu clave (precio de enero de 2027: puede cambiar). " +
	"Puede cobrarlo aunque la imagen no te guste, no llegue o detengas la tarea.\n" +
	"Google recibe solo el pedido de abajo, ningún archivo del proyecto."

// runImage asks for the image of a task and leaves it in the copy. The service only gets the request: it
// sees no files and the name of the new one is not its choice.
func (m *Manager) runImage(ctx context.Context, copyDir string, t *Task) error {
	if m.Images == nil {
		return errNanoBanana
	}
	p, err := m.Images.Generate(ctx, t.Prompt)
	t.Summary, t.Usage, t.USD = clip(clean(p.Text, true), maxSummary), p.Usage, p.USD
	if err != nil {
		if ctx.Err() != nil && t.Summary == "" { // also when the user stopped it, which shows no error
			t.Summary = "La tarea se detuvo con el pedido en curso: Google puede cobrar la imagen igual."
		}
		return err
	}
	// It is paid: it is kept apart first, whatever happens with the copy.
	file := m.path(t.ID, "image"+p.Ext)
	if err := os.WriteFile(file, p.Data, 0o600); err != nil {
		return err
	}
	t.Image = file
	name := imageName(t.Title)
	for n := 1; ; n++ {
		if n > 1 {
			name = imageName(t.Title) + "-" + strconv.Itoa(n)
		}
		f, err := os.OpenFile(filepath.Join(copyDir, name+p.Ext), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) && n < 1000 {
			continue
		}
		if err != nil {
			return err
		}
		_, err = f.Write(p.Data)
		return errors.Join(err, f.Close())
	}
}

var plain = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n")

// imageName makes a file name out of a title.
func imageName(title string) string {
	words := strings.FieldsFunc(plain.Replace(strings.ToLower(title)), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
	name := "imagen"
	for _, w := range words {
		if len(name)+len(w) > 50 {
			break
		}
		name += "-" + w
	}
	return name
}

// ImageFile returns the path of the image a task left.
func (m *Manager) ImageFile(id string) (string, error) {
	t, err := m.Get(id)
	if err != nil {
		return "", err
	}
	if t.Image == "" {
		return "", ErrNotFound
	}
	// Built here, as the patch's: never the path written in the file of the task.
	return m.path(t.ID, "image"+filepath.Ext(t.Image)), nil
}
