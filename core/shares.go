package core

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"os"
	"strconv"
	"strings"
	"time"
)

type share struct {
	ID        string
	Path      string
	Expires   int64
	Remaining int
	Size      int64
	Modified  int64
}

func token(size int) string {
	data := make([]byte, size)
	rand.Read(data)
	return base64.RawURLEncoding.EncodeToString(data)
}

func validToken(id string, size int) bool {
	if len(id) != size {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func verifier(id, code string) []byte {
	sum := sha256.Sum256([]byte(id + ":" + code))
	return sum[:]
}

func (s *store) createShare(name string, hours, count int) (share, string, error) {
	if hours < 1 || hours > 720 || count < 1 || count > 1000 {
		return share{}, "", invalid
	}
	info, err := s.stat(name)
	if err != nil || !info.Mode().IsRegular() {
		return share{}, "", missing
	}
	value, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return share{}, "", err
	}
	code := fmt.Sprintf("%06d", value.Int64())
	x := share{token(24), name, time.Now().Add(time.Duration(hours) * time.Hour).Unix(), count, info.Size(), info.ModTime().UnixNano()}
	_, err = s.db.Exec("INSERT INTO shares(id,path,verifier,expires,remaining,size,modified) VALUES(?,?,?,?,?,?,?)",
		x.ID, x.Path, verifier(x.ID, code), x.Expires, x.Remaining, x.Size, x.Modified)
	return x, code, err
}

func (s *store) shares() ([]share, error) {
	result := []share{}
	rows, err := s.db.Query("SELECT id,path,expires,remaining,size,modified FROM shares WHERE expires>? ORDER BY expires", time.Now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var x share
		if err := rows.Scan(&x.ID, &x.Path, &x.Expires, &x.Remaining, &x.Size, &x.Modified); err != nil {
			return nil, err
		}
		result = append(result, x)
	}
	return result, rows.Err()
}

func (s *store) shareFile(id string) (share, []byte, *os.File, error) {
	if !validToken(id, 32) {
		return share{}, nil, nil, missing
	}
	var x share
	var code []byte
	err := s.db.QueryRow("SELECT id,path,expires,remaining,size,modified,verifier FROM shares WHERE id=? AND expires>? AND remaining>0", id, time.Now().Unix()).
		Scan(&x.ID, &x.Path, &x.Expires, &x.Remaining, &x.Size, &x.Modified, &code)
	if errors.Is(err, sql.ErrNoRows) {
		err = missing
	}
	if err != nil {
		return x, nil, nil, err
	}
	info, err := s.stat(x.Path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != x.Size || info.ModTime().UnixNano() != x.Modified {
		return x, nil, nil, missing
	}
	f, err := s.root.Open(x.Path)
	return x, code, f, err
}

func (s *store) countDownload(id string) error {
	result, err := s.db.Exec("UPDATE shares SET remaining=remaining-1 WHERE id=? AND expires>? AND remaining>0", id, time.Now().Unix())
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return missing
	}
	return nil
}

func (e *Engine) sign(scope string, expires int64) string {
	payload := strconv.FormatInt(expires, 10)
	sig := hmac.New(sha256.New, e.secret)
	sig.Write([]byte(scope + ":" + payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(sig.Sum(nil))
}

func (e *Engine) validSignature(scope, value string) bool {
	ts, _, found := strings.Cut(value, ".")
	if !found {
		return false
	}
	expiry, err := strconv.ParseInt(ts, 10, 64)
	return err == nil && expiry >= time.Now().Unix() && hmac.Equal([]byte(value), []byte(e.sign(scope, expiry)))
}
