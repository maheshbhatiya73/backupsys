package notify

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strings"
)

type SMTPConfig struct {
	Enabled bool
	From, To, Server, User, Password string
	Port int
	TLS  bool
}

func SendSMTP(cfg SMTPConfig, subject, body string) error {
	if !cfg.Enabled { return nil }
	addr := fmt.Sprintf("%s:%d", cfg.Server, cfg.Port)
	to := strings.Split(cfg.To, ",")
	msg := "From: " + cfg.From + "\r\n" +
		"To: " + cfg.To + "\r\n" +
		"Subject: " + subject + "\r\n\r\n" + body + "\r\n"

	auth := smtp.PlainAuth("", cfg.User, cfg.Password, cfg.Server)

	if cfg.TLS {
		conn, err := tls.Dial("tcp", addr, &tls.Config{ServerName: cfg.Server})
		if err != nil { return err }
		c, err := smtp.NewClient(conn, cfg.Server)
		if err != nil { return err }
		defer c.Quit()
		if err = c.Auth(auth); err != nil { return err }
		if err = c.Mail(cfg.From); err != nil { return err }
		for _, r := range to {
			if err = c.Rcpt(strings.TrimSpace(r)); err != nil { return err }
		}
		w, err := c.Data()
		if err != nil { return err }
		if _, err = w.Write([]byte(msg)); err != nil { return err }
		return w.Close()
	}
	return smtp.SendMail(addr, auth, cfg.From, to, []byte(msg))
}

func DialTCP(host string, port int) error {
	conn, err := net.Dial("tcp", fmt.Sprintf("%s:%d", host, port))
	if err != nil { return err }
	return conn.Close()
}
