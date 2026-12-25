package main

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:0", "address to listen on")
	target := flag.String("target", "", "the URL switchboard printed, with its ?token=")
	pin := flag.String("fingerprint", "", "the certificate SHA-256 fingerprint switchboard printed")
	flag.Parse()
	u, err := url.Parse(*target)
	if err != nil || u.Scheme != "https" || u.Query().Get("token") == "" {
		log.Fatalf("-target needs switchboard's https URL with ?token=, got %q", *target)
	}
	if *pin == "" {
		log.Fatal("-fingerprint needs the certificate fingerprint switchboard printed")
	}
	cookie := "switchboard=" + u.Query().Get("token")
	p := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(&url.URL{Scheme: u.Scheme, Host: u.Host})
			r.Out.Header.Set("Cookie", cookie)
			r.Out.Header.Set("Origin", u.Scheme+"://"+u.Host)
		},
		Transport: &http.Transport{TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true,
			VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
				if len(raw) == 0 || !strings.EqualFold(fingerprint(raw[0]), *pin) {
					return errors.New("switchboard's certificate does not match -fingerprint")
				}
				return nil
			},
		}},
	}
	log.Fatal(http.ListenAndServe(*listen, p))
}

func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	hex := make([]string, len(sum))
	for i, c := range sum {
		hex[i] = fmt.Sprintf("%02X", c)
	}
	return strings.Join(hex, ":")
}
