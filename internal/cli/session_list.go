package cli

import (
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

func newSessionListCmd() *cobra.Command {
	var limit int
	var consumer, since string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "Lista las sesiones de consumo, las más recientes primero",
		Long: `Lista las sesiones que abrieron agentes y clientes (MCP, API, hooks): id,
inicio, consumidor, versión fijada, cuántas consultas hicieron y cuántas
entradas recibieron completas. Con el id, bita session show <id> da el detalle.`,
		Example: "  bita session list\n  bita session list --since 24h --consumer local",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cwd()
			if err != nil {
				return err
			}
			out, err := runSessionList(dir, consumer, since, limit)
			return printResult(cmd, out, err)
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 20, "máximo de sesiones a mostrar")
	cmd.Flags().StringVar(&consumer, "consumer", "", "solo sesiones de este consumidor (id de token o \"local\")")
	cmd.Flags().StringVar(&since, "since", "", "solo sesiones recientes: 30d, 12h, 90m")
	return cmd
}

func runSessionList(dir, consumer, since string, limit int) (string, error) {
	if limit <= 0 {
		return "", fmt.Errorf("--limit debe ser mayor que 0")
	}
	var from time.Time
	if since != "" {
		d, err := parseTTL(since)
		if err != nil || d == 0 {
			return "", fmt.Errorf("--since %q inválido: usa 30d, 12h o 90m", since)
		}
		from = time.Now().Add(-d)
	}
	_, st, err := openPackage(dir)
	if err != nil {
		return "", err
	}
	defer st.Close()
	sessions, err := st.ListSessions(consumer, from, limit)
	if err != nil {
		return "", err
	}
	if len(sessions) == 0 {
		return "No hay sesiones registradas.", nil
	}
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tINICIO\tCONSUMIDOR\tVERSIÓN\tCONSULTAS\tLEÍDAS")
	for _, s := range sessions {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%d\n", s.ID, s.CreatedAt.Local().Format("2006-01-02 15:04:05"),
			s.Consumer, s.Version, s.Queries, s.FullReads)
	}
	tw.Flush()
	return strings.TrimRight(b.String(), "\n"), nil
}
