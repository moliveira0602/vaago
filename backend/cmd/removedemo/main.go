// Comando removedemo: elimina uma barbearia (p.ex. a de demonstração) e os acessos que só existiam para ela.
//
//	removedemo -slug barbearia-central            mostra o que seria eliminado (não altera nada)
//	removedemo -slug barbearia-central -confirm   elimina, numa única transação. NÃO SE DESFAZ: faça antes uma cópia de segurança.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vaggo/backend/internal/removetenant"
)

func main() {
	slug := flag.String("slug", "", "identificador da barbearia")
	confirm := flag.Bool("confirm", false, "eliminar de facto (por defeito só simula)")
	flag.Parse()
	if *slug == "" || os.Getenv("DATABASE_URL") == "" {
		fmt.Fprintln(os.Stderr, "uso: removedemo -slug <identificador> [-confirm]  (com DATABASE_URL definido)")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "base de dados:", err)
		os.Exit(1)
	}
	defer pool.Close()

	plan, err := removetenant.Build(ctx, pool, *slug)
	if errors.Is(err, removetenant.ErrNotFound) {
		fmt.Printf("a barbearia %q não existe (nada a fazer)\n", *slug)
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
	fmt.Printf("Barbearia: %s (%s)\n", plan.Name, plan.Slug)
	labels := make([]string, 0, len(plan.Counts))
	for k := range plan.Counts {
		labels = append(labels, k)
	}
	sort.Strings(labels)
	for _, k := range labels {
		fmt.Printf("  %-14s %d\n", k, plan.Counts[k])
	}
	fmt.Printf("Acessos que também desaparecem (%d):\n", len(plan.Users))
	for _, u := range plan.Users {
		fmt.Println("  -", u)
	}
	if !*confirm {
		fmt.Println("\nSIMULAÇÃO: nada foi alterado. Acrescente -confirm para eliminar (não se desfaz).")
		return
	}
	done, err := removetenant.Execute(ctx, pool, *slug)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ERRO (nada foi eliminado):", err)
		os.Exit(1)
	}
	fmt.Printf("\nEliminada a barbearia %q e %d acessos.\n", done.Slug, len(done.Users))
}
