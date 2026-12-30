package cmd

import (
	"crypto/tls"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"syscall"

	"github.com/fairy-pitta/portree/internal/cert"
	"github.com/fairy-pitta/portree/internal/logging"
	"github.com/fairy-pitta/portree/internal/process"
	"github.com/fairy-pitta/portree/internal/proxy"
	"github.com/fairy-pitta/portree/internal/state"
	"github.com/spf13/cobra"
)

var proxyCmd = &cobra.Command{
	Use:   "proxy",
	Short: "Manage the reverse proxy",
	Long:  "Start or stop the reverse proxy for subdomain-based routing.",
}

var proxyStartCmd = &cobra.Command{
	Use:   "start",
	Short: "Start the reverse proxy",
	Long: `Start the reverse proxy in the foreground.

Launches HTTP listeners for each configured proxy_port, routing requests
based on the Host header subdomain (e.g., feature-auth.localhost:3000).
The proxy runs until interrupted with Ctrl+C (SIGINT) or SIGTERM.

Use --https to enable HTTPS with auto-generated certificates, or
--cert and --key to provide your own certificate and key files.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		stateDir := filepath.Join(commonRoot, ".portree")
		store, err := state.NewFileStore(stateDir)
		if err != nil {
			return fmt.Errorf("creating state store: %w", err)
		}

		httpsFlag, _ := cmd.Flags().GetBool("https")
		certFile, _ := cmd.Flags().GetString("cert")
		keyFile, _ := cmd.Flags().GetString("key")

		// Build TLS config if HTTPS is requested.
		var tlsConfig *tls.Config
		if httpsFlag || certFile != "" || keyFile != "" {
			if (certFile != "") != (keyFile != "") {
				return fmt.Errorf("--cert and --key must be specified together")
			}

			if certFile == "" {
				// Auto-generate certificates.
				certDir := filepath.Join(stateDir, "certs")
				paths, err := cert.EnsureCerts(certDir)
				if err != nil {
					return fmt.Errorf("generating certificates: %w", err)
				}
				certFile = paths.ServerCert
				keyFile = paths.ServerKey
				logging.Verbose("using auto-generated certificates in %s", certDir)
			}

			keypair, err := tls.LoadX509KeyPair(certFile, keyFile)
			if err != nil {
				return fmt.Errorf("loading TLS certificate: %w", err)
			}
			tlsConfig = &tls.Config{
				Certificates: []tls.Certificate{keypair},
			}
		}

		resolver := proxy.NewResolver(cfg, store)
		server := proxy.NewProxyServer(resolver, tlsConfig)

		// Collect proxy ports.
		proxyPorts := map[string]int{}
		for name, svc := range cfg.Services {
			proxyPorts[name] = svc.ProxyPort
		}

		if err := server.Start(proxyPorts); err != nil {
			return err
		}

		// Update state.
		isHTTPS := tlsConfig != nil
		processStart, err := process.StartTime(os.Getpid())
		if err != nil {
			logging.Warn("the proxy record holds no start time: %v", err)
		}
		if err := store.WithLock(func() error {
			st, e := store.Load()
			if e != nil {
				return e
			}
			st.Proxy = state.ProxyState{
				PID:    os.Getpid(),
				Status: state.StatusRunning,
				HTTPS:  isHTTPS,

				ProcessStart: processStart,
			}
			return store.Save(st)
		}); err != nil {
			logging.Warn("failed to save proxy state: %v", err)
		}

		scheme := server.Scheme()

		fmt.Println("Proxy started:")
		// Sort for consistent output.
		names := make([]string, 0, len(proxyPorts))
		for name := range proxyPorts {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			fmt.Printf("  :%d → %s services\n", proxyPorts[name], name)
		}

		fmt.Println("\nAccess your services at:")
		fmt.Printf("  %s://<branch-slug>.localhost:<proxy_port>\n", scheme)

		// Wait for interrupt.
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		<-sig

		fmt.Println("\nStopping proxy...")
		if err := server.Stop(); err != nil {
			logging.Warn("error stopping proxy server: %v", err)
		}

		if err := store.WithLock(func() error {
			st, e := store.Load()
			if e != nil {
				return e
			}
			if st.Proxy.PID != os.Getpid() {
				// Another proxy has recorded itself since.
				return nil
			}
			st.Proxy = state.ProxyState{Status: state.StatusStopped}
			return store.Save(st)
		}); err != nil {
			logging.Warn("failed to update proxy state: %v", err)
		}

		fmt.Println("Proxy stopped.")
		return nil
	},
}

// signalProxy sends a signal to the proxy process. Tests replace it.
var signalProxy proxy.SignalFunc = syscall.Kill

var proxyStopCmd = &cobra.Command{
	Use:   "stop",
	Short: "Stop the reverse proxy",
	Long: `Stop a running reverse proxy process.

Sends SIGTERM to the proxy process recorded in the state file, waits until
the process has ended, and updates the state to stopped. If the process does
not end in time, the command reports it, leaves it running, and fails.

A recorded process that is not the proxy gets no signal. When the record does
not show whether it is the proxy, the command says so and fails.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		stateDir := filepath.Join(commonRoot, ".portree")
		store, err := state.NewFileStore(stateDir)
		if err != nil {
			return fmt.Errorf("creating state store: %w", err)
		}

		stopped, err := proxy.Stop(store, signalProxy, proxy.StopTimeout(len(cfg.Services)))
		if err != nil {
			return err
		}
		if stopped {
			fmt.Println("Proxy stopped.")
		} else {
			fmt.Println("Proxy is not running.")
		}
		return nil
	},
}

func init() {
	proxyStartCmd.Flags().Bool("https", false, "Enable HTTPS with auto-generated certificates")
	proxyStartCmd.Flags().String("cert", "", "Path to TLS certificate file")
	proxyStartCmd.Flags().String("key", "", "Path to TLS private key file")

	proxyCmd.AddCommand(proxyStartCmd)
	proxyCmd.AddCommand(proxyStopCmd)
	rootCmd.AddCommand(proxyCmd)
}
