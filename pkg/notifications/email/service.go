package email

import (
	"bytes"
	"fmt"
	"io"
	"text/template"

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

	// Add attachments if any
	for _, attachment := range attachments {
		m.Attach(attachment.Name,
			gomail.SetHeader(map[string][]string{"Content-Type": {attachment.ContentType}}),
			gomail.SetCopyFunc(func(w io.Writer) error {
				_, err := w.Write(attachment.Content)
				return err
			}),
		)
	}

	d := gomail.NewDialer(s.Credentials.Host, s.Credentials.Port, s.Credentials.Email, s.Credentials.Password)
	// Send the email
	if err := d.DialAndSend(m); err != nil {
		return err
	}

	return nil
}

// Render executes the HTML template templateName found in templatesPath with data.
func Render(templatesPath string, templateName string, data interface{}) (string, error) {
	t, err := template.ParseFiles(templatesPath + "/" + templateName + ".html")
	if err != nil {
		return "", err
	}

	var body bytes.Buffer
	if err := t.Execute(&body, data); err != nil {
		return "", err
	}

	return body.String(), nil
}
