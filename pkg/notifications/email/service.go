package email

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/gomail.v2"
)

type emailService struct {
	TemplatesPath string
	Credentials   Credentials
}

func NewEmailService(templatesPath string, credentials Credentials) EmailService {
	return &emailService{
		TemplatesPath: templatesPath,
		Credentials:   credentials,
	}
}

func (s *emailService) Send(to string, subject string, templateName string, data interface{}, attachments ...Attachment) error {
	m := gomail.NewMessage()

	m.SetHeader("From", fmt.Sprintf("\"Balade EcoLogique\" <%s>", s.Credentials.Email))
	m.SetHeader("To", to)
	m.SetHeader("Reply-To", s.Credentials.Email)
	m.SetHeader("Subject", subject)

	body, err := Render(s.TemplatesPath, templateName, data)
	if err != nil {
		return err
	}

	m.SetBody("text/html", body)

	images, err := imagesOf(s.TemplatesPath, body)
	if err != nil {
		return err
	}
	for _, image := range images {
		m.Embed(image.Name, gomail.SetCopyFunc(copyOf(image.Content)))
	}

	// Add attachments if any
	for _, attachment := range attachments {
		m.Attach(attachment.Name,
			gomail.SetHeader(map[string][]string{"Content-Type": {attachment.ContentType}}),
			gomail.SetCopyFunc(copyOf(attachment.Content)),
		)
	}

	d := gomail.NewDialer(s.Credentials.Host, s.Credentials.Port, s.Credentials.Email, s.Credentials.Password)
	// Send the email
	if err := d.DialAndSend(m); err != nil {
		return err
	}

	return nil
}

func copyOf(content []byte) func(io.Writer) error {
	return func(w io.Writer) error {
		_, err := w.Write(content)
		return err
	}
}

var embeddedImage = regexp.MustCompile(`src="cid:([a-z0-9-]+\.png)"`)

// imagesOf reads the images shown by the body, from the images directory of
// templatesPath. They travel with the email, which depends on no site.
func imagesOf(templatesPath string, body string) ([]Attachment, error) {
	var images []Attachment
	for _, match := range embeddedImage.FindAllStringSubmatch(body, -1) {
		name := match[1]
		if slices.ContainsFunc(images, func(image Attachment) bool { return image.Name == name }) {
			continue
		}
		content, err := os.ReadFile(filepath.Join(templatesPath, "images", name))
		if err != nil {
			return nil, fmt.Errorf("failed to read an image of the email: %w", err)
		}
		images = append(images, Attachment{Name: name, ContentType: "image/png", Content: content})
	}
	return images, nil
}

// pair is what a shared part of the templates takes when it needs two values.
type pair struct {
	First, Second string
}

var templateFuncs = template.FuncMap{
	"pair": func(first, second string) pair { return pair{first, second} },
	// address is a URL as read by a person, without its scheme.
	"address": func(url string) string {
		return strings.TrimPrefix(strings.TrimPrefix(url, "https://"), "http://")
	},
}

// Render executes the HTML template templateName found in templatesPath with
// data. The template fills the layout of common.html, shared by every email.
// The texts of data are escaped.
func Render(templatesPath string, templateName string, data interface{}) (string, error) {
	t, err := template.New("").Funcs(templateFuncs).ParseFiles(
		filepath.Join(templatesPath, "common.html"),
		filepath.Join(templatesPath, templateName+".html"),
	)
	if err != nil {
		return "", err
	}

	var body bytes.Buffer
	if err := t.ExecuteTemplate(&body, "email", data); err != nil {
		return "", err
	}

	return body.String(), nil
}
