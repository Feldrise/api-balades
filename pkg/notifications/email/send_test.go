package email_test

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"feldrise.com/balade/pkg/notifications/email"
)

// smtpServer receives a single email on a local port, and hands it over.
func smtpServer(t *testing.T) (credentials email.Credentials, received <-chan []byte) {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })

	messages := make(chan []byte, 1)
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		defer connection.Close()
		reader := bufio.NewReader(connection)
		fmt.Fprint(connection, "220 test\r\n")
		for {
			command, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			switch strings.ToUpper(strings.TrimSpace(command)) {
			case "DATA":
				fmt.Fprint(connection, "354 go on\r\n")
				var message bytes.Buffer
				for {
					line, err := reader.ReadString('\n')
					if err != nil || line == ".\r\n" {
						break
					}
					message.WriteString(strings.TrimPrefix(line, "."))
				}
				messages <- message.Bytes()
				fmt.Fprint(connection, "250 ok\r\n")
			case "QUIT":
				fmt.Fprint(connection, "221 bye\r\n")
				return
			default:
				fmt.Fprint(connection, "250 ok\r\n")
			}
		}
	}()

	port := listener.Addr().(*net.TCPAddr).Port
	return email.Credentials{Host: "127.0.0.1", Port: port, Email: "contact@balade.test"}, messages
}

// filesOf collects the files of the message by Content-ID, or by name for the
// attachments.
func filesOf(t *testing.T, contentType string, body io.Reader, files map[string][]byte) {
	t.Helper()

	media, parameters, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.HasPrefix(media, "multipart/") {
		return
	}
	parts := multipart.NewReader(body, parameters["boundary"])
	for {
		part, err := parts.NextPart()
		if err != nil {
			return
		}
		name := part.Header.Get("Content-ID")
		if name == "" {
			name = part.FileName()
		}
		if name == "" {
			filesOf(t, part.Header.Get("Content-Type"), part, files)
			continue
		}
		content, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = content
	}
}

func TestAnEmailTravelsWithTheImagesItShowsAndItsAttachments(t *testing.T) {
	credentials, received := smtpServer(t)
	service := email.NewEmailService(templatesPath, credentials)

	err := service.Send("claire@example.com", "Votre bon cadeau de 30 €", "gift_voucher", samples("Claire")["gift_voucher"],
		email.Attachment{Name: "bon.pdf", ContentType: "application/pdf", Content: []byte("%PDF")})
	if err != nil {
		t.Fatal(err)
	}

	message, err := mail.ReadMessage(bytes.NewReader(<-received))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	filesOf(t, message.Header.Get("Content-Type"), message.Body, files)

	if string(files["bon.pdf"]) != "%PDF" || len(files) != 3 {
		t.Errorf("expected the voucher and 2 images, got %d files", len(files))
	}
	for _, name := range []string{"logo.png", "scene-cerf.png"} {
		expected, err := os.ReadFile(filepath.Join(templatesPath, "images", name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(files["<"+name+">"], expected) {
			t.Errorf("expected the image %s in the email", name)
		}
	}
}
