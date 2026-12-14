package config_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/internal/config"
	. "github.com/onsi/gomega"
)

func TestValidateTLSConfig(t *testing.T) {
	g := NewWithT(t)

	tempFile, err := os.CreateTemp("", "certfile")
	g.Expect(err).NotTo(HaveOccurred())
	t.Cleanup(func() {
		g.Expect(os.Remove(tempFile.Name())).To(Succeed())
	})

	tt := []struct {
		name      string
		expected  func(*WithT, error)
		tlsConfig config.TLSConfig
	}{
		{
			name: "when all config is valid, no error should occur",
			tlsConfig: config.TLSConfig{
				CertFile:       tempFile.Name(),
				KeyFile:        tempFile.Name(),
				ClientCAFile:   tempFile.Name(),
				ValidateClient: true,
			},
			expected: func(g *WithT, err error) {
				g.Expect(err).NotTo(HaveOccurred())
			},
		},
		{
			name: "when CertFile is not set, an error should be returned",
			tlsConfig: config.TLSConfig{
				CertFile: "",
			},
			expected: func(g *WithT, err error) {
				g.Expect(err).To(HaveOccurred())
				g.Expect(err).To(MatchError("certificate file path is required when running securely"))
			},
		},
		{
			name: "when KeyFile is not set, an error should be returned",
			tlsConfig: config.TLSConfig{
				CertFile: "certfile",
				KeyFile:  "",
			},
			expected: func(g *WithT, err error) {
				g.Expect(err).To(HaveOccurred())
				g.Expect(err).To(MatchError("certificate key file path is required when running securely"))
			},
		},
		{
			name: "when the ValidateClient is set but ClientCAFile is not set, an error should be returned",
			tlsConfig: config.TLSConfig{
				CertFile:       "certfile",
				KeyFile:        "keyfile",
				ValidateClient: true,
			},
			expected: func(g *WithT, err error) {
				g.Expect(err).To(HaveOccurred())
				g.Expect(err.Error()).To(ContainSubstring("client certificate key file path is required when running mTLS"))
			},
		},
		{
			name: "when the ClientCAFile is set but ValidateClient is not set, an error should be returned",
			tlsConfig: config.TLSConfig{
				CertFile:     tempFile.Name(),
				KeyFile:      tempFile.Name(),
				ClientCAFile: tempFile.Name(),
			},
			expected: func(g *WithT, err error) {
				g.Expect(err).To(HaveOccurred())
				g.Expect(err.Error()).To(ContainSubstring("client CA file is set but client certificate validation is not enabled"))
			},
		},
		{
			name: "when the given CertFile is not an existing file, an error should be returned",
			tlsConfig: config.TLSConfig{
				CertFile: "certfile",
				KeyFile:  "keyfile",
			},
			expected: func(g *WithT, err error) {
				g.Expect(err).To(HaveOccurred())
				g.Expect(err.Error()).To(ContainSubstring("certificate file certfile does not exist"))
			},
		},
		{
			name: "when the given KeyFile is not an existing file, an error should be returned",
			tlsConfig: config.TLSConfig{
				CertFile: tempFile.Name(),
				KeyFile:  "keyfile",
			},
			expected: func(g *WithT, err error) {
				g.Expect(err).To(HaveOccurred())
				g.Expect(err.Error()).To(ContainSubstring("key file keyfile does not exist"))
			},
		},
		{
			name: "when the ClientCAFile is set and is not an existing file, an error should be returned",
			tlsConfig: config.TLSConfig{
				CertFile:       tempFile.Name(),
				KeyFile:        tempFile.Name(),
				ValidateClient: true,
				ClientCAFile:   "clientcafile",
			},
			expected: func(g *WithT, err error) {
				g.Expect(err).To(HaveOccurred())
				g.Expect(err.Error()).To(ContainSubstring("client CA file clientcafile does not exist"))
			},
		},
		{
			name: "when Insecure is set, no error should have occurred",
			tlsConfig: config.TLSConfig{
				Insecure: true,
			},
			expected: func(g *WithT, err error) {
				g.Expect(err).NotTo(HaveOccurred())
			},
		},
		{
			name: "when Insecure and CertFile are set, an error should be returned",
			tlsConfig: config.TLSConfig{
				Insecure: true,
				CertFile: "certfile",
			},
			expected: func(g *WithT, err error) {
				g.Expect(err).To(HaveOccurred())
				g.Expect(err).To(MatchError("cannot specify tls certificate details when running insecurely"))
			},
		},
		{
			name: "when Insecure and KeyFile are set, an error should be returned",
			tlsConfig: config.TLSConfig{
				Insecure: true,
				KeyFile:  "keyfile",
			},
			expected: func(g *WithT, err error) {
				g.Expect(err).To(HaveOccurred())
				g.Expect(err).To(MatchError("cannot specify tls certificate details when running insecurely"))
			},
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.tlsConfig.Validate()
			tc.expected(g, err)
		})
	}
}

func TestValidateSocketDir(t *testing.T) {
	tt := []struct {
		name      string
		dir       string
		expectErr bool
	}{
		{
			name: "when the dir is the default, no error should occur",
			dir:  "/run/flintlock",
		},
		{
			name: "when the dir is at the maximum length, no error should occur",
			dir:  "/" + strings.Repeat("a", models.MaxSocketDirLength()-1),
		},
		{
			name:      "when the dir is over the maximum length, an error should be returned",
			dir:       "/" + strings.Repeat("a", models.MaxSocketDirLength()),
			expectErr: true,
		},
		{
			name:      "when the dir is relative, an error should be returned",
			dir:       "run/flintlock",
			expectErr: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			err := config.ValidateSocketDir(tc.dir)
			if tc.expectErr {
				g.Expect(err).To(HaveOccurred())
			} else {
				g.Expect(err).NotTo(HaveOccurred())
			}
		})
	}
}

func TestValidateSnapshotLimits(t *testing.T) {
	tt := []struct {
		name       string
		pause      time.Duration
		concurrent int
		wantErr    string
	}{
		{name: "valid", pause: 10 * time.Second, concurrent: 1},
		{name: "no pause", pause: 0, concurrent: 1, wantErr: "snapshot-max-pause"},
		{name: "negative pause", pause: -time.Second, concurrent: 1, wantErr: "snapshot-max-pause"},
		{name: "no capture at a time", pause: time.Second, concurrent: 0, wantErr: "snapshot-max-concurrent"},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			cfg := &config.Config{SnapshotMaxPause: tc.pause, SnapshotMaxConcurrent: tc.concurrent}
			err := cfg.ValidateSnapshotLimits()

			if tc.wantErr == "" {
				g.Expect(err).NotTo(HaveOccurred())
			} else {
				g.Expect(err).To(MatchError(ContainSubstring(tc.wantErr)))
			}
		})
	}
}
