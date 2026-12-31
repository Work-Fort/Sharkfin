// SPDX-License-Identifier: Apache-2.0
package teams

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/log"

	hivev1 "github.com/Work-Fort/Proto/gen/go/workfort/hive/v1"
	"github.com/Work-Fort/Proto/wire"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const (
	directoryPath   = "/v1/directory/teams"
	requestTimeout  = 10 * time.Second
	maxResponseSize = 8 << 20
)

// Config locates Hive and the client certificate used to authenticate to it.
type Config struct {
	URL      string // base URL; must be https
	CAFile   string // PEM bundle trusted for Hive; system roots when empty
	CertFile string
	KeyFile  string
	// PollInterval is how often Hive is asked for changes; PollInterval
	// (the package constant) when zero.
	PollInterval time.Duration
}

// client fetches the team directory over mTLS. It is not safe for concurrent use.
type client struct {
	cfg      Config
	endpoint string
	http     *http.Client
	material []byte // TLS files http was built from
}

func newClient(cfg Config) (*client, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("parse Hive URL: %w", err)
	}
	if u.Scheme != "https" || u.Host == "" {
		return nil, errors.New("the Hive URL must be an https URL")
	}
	if cfg.CertFile == "" || cfg.KeyFile == "" {
		return nil, errors.New("a client certificate and key are required for Hive")
	}
	c := &client{cfg: cfg, endpoint: u.JoinPath(directoryPath).String()}
	if err := c.reloadTLS(); err != nil {
		return nil, err
	}
	return c, nil
}

// reloadTLS rebuilds the HTTP client when a TLS file changed on disk, so
// rotated certificates are picked up without a restart.
func (c *client) reloadTLS() error {
	cert, err := os.ReadFile(c.cfg.CertFile)
	if err != nil {
		return fmt.Errorf("read Hive client certificate: %w", err)
	}
	key, err := os.ReadFile(c.cfg.KeyFile)
	if err != nil {
		return fmt.Errorf("read Hive client key: %w", err)
	}
	var ca []byte
	if c.cfg.CAFile != "" {
		if ca, err = os.ReadFile(c.cfg.CAFile); err != nil {
			return fmt.Errorf("read Hive CA: %w", err)
		}
	}
	material := bytes.Join([][]byte{cert, key, ca}, []byte{0})
	if c.http != nil && bytes.Equal(material, c.material) {
		return nil
	}

	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return fmt.Errorf("load Hive client certificate: %w", err)
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}
	if c.cfg.CAFile != "" {
		tlsCfg.RootCAs = x509.NewCertPool()
		if !tlsCfg.RootCAs.AppendCertsFromPEM(ca) {
			return fmt.Errorf("no valid PEM certificates found in %s", c.cfg.CAFile)
		}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tlsCfg
	if c.http != nil {
		c.http.CloseIdleConnections()
	}
	c.http = &http.Client{
		Timeout:   requestTimeout,
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	c.material = material
	return nil
}

// fetch returns the current directory, or nil when Hive answers that etag is
// still current.
func (c *client) fetch(ctx context.Context, etag string) (*domain.TeamSnapshot, error) {
	body, header, err := c.get(ctx, c.endpoint, etag)
	if err != nil || body == nil {
		return nil, err
	}
	return decode(body, header)
}

// fetchHistory returns the current directory with its creation history. It never
// accepts "not modified".
func (c *client) fetchHistory(ctx context.Context) (*domain.TeamSnapshot, *History, error) {
	body, header, err := c.get(ctx, c.endpoint, "")
	if err != nil {
		return nil, nil, err
	}
	snap, err := decode(body, header)
	if err != nil {
		return nil, nil, err
	}
	history, err := decodeHistory(body)
	if err != nil {
		return nil, nil, err
	}
	return snap, history, nil
}

// fetchCheckpoint returns the creation history at one sequence number.
func (c *client) fetchCheckpoint(ctx context.Context, seq uint64) (*Checkpoint, error) {
	body, _, err := c.get(ctx, c.endpoint+"/history-checkpoint?seq="+strconv.FormatUint(seq, 10), "")
	if err != nil {
		return nil, err
	}
	return decodeCheckpoint(body)
}

// get returns the body and the ETag, or no body when Hive answers that etag is
// still current.
func (c *client) get(ctx context.Context, address, etag string) ([]byte, string, error) {
	if err := c.reloadTLS(); err != nil {
		log.Warn("teams: keeping the previously loaded Hive TLS files", "err", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "application/json")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusNotModified && etag != "":
		return nil, "", nil
	case resp.StatusCode != http.StatusOK:
		return nil, "", fmt.Errorf("unexpected status %d from Hive", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return nil, "", fmt.Errorf("read Hive response: %w", err)
	}
	if len(body) > maxResponseSize {
		return nil, "", errors.New("the Hive response is too large")
	}
	return body, resp.Header.Get("ETag"), nil
}

// decode validates a directory response. Anything that breaks the contract
// rejects the whole response, so the saved snapshot stays in use.
//
// The body is read with the shared Proto type (hivev1.TeamDirectory), which
// accepts both today's Hive JSON and the ProtoJSON form. ProtoJSON leaves out
// an empty teams list, so a missing list is accepted only when team_count is
// present and 0; without team_count, teams must be present as before.
func decode(body []byte, headerETag string) (*domain.TeamSnapshot, error) {
	var dir hivev1.TeamDirectory
	if err := wire.Unmarshal(body, &dir); err != nil {
		return nil, fmt.Errorf("invalid Hive response: %w", err)
	}
	if dir.TeamCount != nil {
		if int(dir.GetTeamCount()) != len(dir.Teams) {
			return nil, fmt.Errorf("invalid Hive response: team_count is %d but %d teams were sent",
				dir.GetTeamCount(), len(dir.Teams))
		}
	} else if !hasTeams(body) {
		return nil, errors.New("invalid Hive response: teams is missing")
	}

	teams := make([]domain.Team, len(dir.Teams))
	slugs := make(map[string]bool, len(teams))
	handles := make(map[string]bool, len(teams))
	for i, pt := range dir.Teams {
		t := &teams[i]
		*t = teamFromProto(pt)
		if t.ID == "" || t.Slug == "" {
			return nil, fmt.Errorf("invalid Hive response: team %d has no id or slug", i)
		}
		if slugs[t.Slug] {
			return nil, fmt.Errorf("invalid Hive response: duplicate team %q", t.Slug)
		}
		slugs[t.Slug] = true

		if t.SharkfinHandle != "" {
			if handles[t.SharkfinHandle] {
				return nil, fmt.Errorf("invalid Hive response: duplicate handle %q", t.SharkfinHandle)
			}
			handles[t.SharkfinHandle] = true
		}
		for _, m := range t.Members {
			valid := (m.Kind == domain.TeamMemberAgent && m.Username != "") ||
				(m.Kind == domain.TeamMemberUser && m.Principal != "")
			if !valid {
				return nil, fmt.Errorf("invalid Hive response: team %q has an invalid member", t.Slug)
			}
		}
	}

	payloadETag := dir.GetEtag()
	etag := headerETag
	if etag == "" && payloadETag != "" {
		etag = payloadETag
		if !strings.HasSuffix(etag, `"`) {
			etag = `"` + etag + `"`
		}
	}
	return &domain.TeamSnapshot{ETag: etag, Teams: teams}, nil
}

// hasTeams reports whether the body carries a non-null teams list. The Proto
// type cannot tell a missing list from an empty one.
func hasTeams(body []byte) bool {
	var probe map[string]json.RawMessage
	if json.Unmarshal(body, &probe) != nil {
		return false
	}
	raw, ok := probe["teams"]
	return ok && !bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// teamFromProto converts a directory team to the domain type. The handle is
// stored without a leading "@".
func teamFromProto(pt *hivev1.DirectoryTeam) domain.Team {
	t := domain.Team{
		ID:             pt.GetId(),
		Slug:           pt.GetSlug(),
		DisplayName:    pt.GetDisplayName(),
		SharkfinHandle: strings.TrimPrefix(pt.GetSharkfinHandle(), "@"),
	}
	if len(pt.Members) > 0 {
		t.Members = make([]domain.TeamMember, len(pt.Members))
		for i, m := range pt.Members {
			t.Members[i] = domain.TeamMember{
				Kind:          m.GetKind(),
				Principal:     m.GetPrincipal(),
				Username:      m.GetUsername(),
				CanHoldHandle: m.GetCanHoldHandle(),
			}
		}
	}
	for _, p := range pt.Projects {
		if p.GetId() == "" {
			log.Warn("teams: ignoring a project without an ID", "team", t.Slug)
			continue
		}
		t.Projects = append(t.Projects, domain.Project{
			ID:                     p.GetId(),
			Name:                   p.GetName(),
			SharkfinHandle:         strings.TrimPrefix(p.GetSharkfinHandle(), "@"),
			EligibleHolderAgentIDs: p.GetEligibleHolderAgentIds(),
		})
	}
	return t
}
