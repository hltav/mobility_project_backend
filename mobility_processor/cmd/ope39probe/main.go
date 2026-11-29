package main

import (
    "context"
    "encoding/json"
    "fmt"
    "os"
    "strconv"
    "time"

    "mobility_processor/internal/sptrans"
)

func main() {
    if len(os.Args) < 2 || len(os.Args) > 11 {
        fmt.Fprintln(os.Stderr, "Uso: go run ./cmd/ope39probe CL1 [CL2 ... CL10]")
        os.Exit(1)
    }

    token := os.Getenv("SPTRANS_API_TOKEN")
    if token == "" {
        fmt.Fprintln(os.Stderr, "SPTRANS_API_TOKEN indisponível")
        os.Exit(1)
    }

    client, err := sptrans.NewClient(token)
    if err != nil {
        fmt.Fprintln(os.Stderr, err)
        os.Exit(1)
    }

    for i, arg := range os.Args[1:] {
        cl, err := strconv.Atoi(arg)
        if err != nil || cl <= 0 {
            fmt.Fprintf(os.Stderr, "CL inválido: %s\n", arg)
            os.Exit(1)
        }

        ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
        stops, err := client.GetStopsByLineContext(ctx, cl)
        cancel()

        if err != nil {
            fmt.Fprintf(os.Stderr, "CL %d: ERRO %v\n", cl, err)
        } else {
            fmt.Fprintf(os.Stderr, "CL %d: %d paradas\n", cl, len(stops))

            if len(stops) > 0 {
                output, err := json.MarshalIndent(stops, "", "  ")
                if err == nil {
                    filename := fmt.Sprintf("/tmp/ope39-cl%d.json", cl)
                    if err := os.WriteFile(filename, output, 0600); err != nil {
                        fmt.Fprintln(os.Stderr, err)
                    } else {
                        fmt.Fprintf(os.Stderr, "  JSON: %s\n", filename)
                    }
                }
            }
        }

        if i < len(os.Args)-2 {
            time.Sleep(2 * time.Second)
        }
    }
}
