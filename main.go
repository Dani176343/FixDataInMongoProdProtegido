package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type Exemplar struct {
	IDExemplar         any    `bson:"idExemplar"`
	CodBarras          string `bson:"codBarras"`
	Localizacao        string `bson:"localizacao"`
	Cota               string `bson:"cota"`
	PoliticaEmprestimo string `bson:"politicaEmprestimo"`
	Circulacao         string `bson:"circulacao"`
}

type Registro struct {
	ID              any        `bson:"_id"`
	IdRegisto       string     `bson:"idRegisto"`
	ListaExemplares []Exemplar `bson:"listaExemplares"`
	DadosExemplar   string     `bson:"dadosExemplar"`
}

func buildDadosExemplar(lista []Exemplar) string {
	// Build a canonical string based ONLY on listaExemplares
	// Format: "<idExemplar> <codBarras> <localizacao> <cota>", with each exemplar separated by two spaces.
	var parts []string
	for _, ex := range lista {
		// idExemplar can be number or string; print as %v
		id := fmt.Sprintf("%v", ex.IDExemplar)
		loc := strings.TrimSpace(ex.Localizacao)
		cod := strings.TrimSpace(ex.CodBarras)
		cota := strings.TrimSpace(ex.Cota)
		// Skip entries without essential fields
		if id == "" || cod == "" {
			continue
		}
		if loc == "" {
			loc = "Sem informação"
		}
		parts = append(parts, fmt.Sprintf("%s %s %s %s", id, cod, loc, cota))
	}
	return strings.Join(parts, "  ")
}

func main() {
	// Flags / envs
	uri := "mongodb://localhost:27017"
	if env := os.Getenv("MONGO_URI"); env != "" {
		uri = env
	}
	dryRun := flag.Bool("dry-run", false, "If true, do not write changes, only log what would change")
	batchSize := flag.Int("batch", 500, "Cursor batch size")
	flag.Parse()

	fmt.Print("Enter idRegisto (or press Enter to process all): ")
	reader := bufio.NewReader(os.Stdin)
	idRegisto, _ := reader.ReadString('\n')
	idRegisto = strings.TrimSpace(idRegisto)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		log.Fatalf("failed to create mongo client: %v", err)
	}
	defer func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer ccancel()
		_ = client.Disconnect(cctx)
	}()

	db := client.Database("dbZahara_local")
	coll := db.Collection("collDadosBib")

	// If idRegisto specified, process only that document and exit
	if idRegisto != "" {
		fo := options.FindOne().SetProjection(bson.M{
			"idRegisto":       1,
			"listaExemplares": 1,
			"dadosExemplar":   1,
		})
		var reg Registro
		err := coll.FindOne(context.Background(), bson.M{"idRegisto": idRegisto}, fo).Decode(&reg)
		if errors.Is(err, mongo.ErrNoDocuments) {
			log.Printf("No document found with idRegisto=%s", idRegisto)
			return
		}
		if err != nil {
			log.Fatalf("findOne error: %v", err)
		}
		newDados := buildDadosExemplar(reg.ListaExemplares)
		if newDados == reg.DadosExemplar {
			log.Printf("No change needed for idRegisto=%s (_id=%v)", reg.IdRegisto, reg.ID)
			return
		}
		if *dryRun {
			log.Printf("Would update idRegisto=%s (_id=%v): dadosExemplar len %d -> %d", reg.IdRegisto, reg.ID, len(reg.DadosExemplar), len(newDados))
			return
		}

		// Print the document that will be updated
		reg.DadosExemplar = newDados
		docBytes, err := json.MarshalIndent(reg, "", "  ")
		if err != nil {
			log.Printf("Error marshaling document for printing: %v", err)
		} else {
			fmt.Println("Updating document:")
			fmt.Println(string(docBytes))
		}

		uctx, ucancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, uerr := coll.UpdateByID(uctx, reg.ID, bson.M{"$set": bson.M{"dadosExemplar": newDados}})
		ucancel()
		if uerr != nil {
			log.Fatalf("update error for idRegisto=%s (_id=%v): %v", reg.IdRegisto, reg.ID, uerr)
		}
		return
	}

	// Create a projection to only fetch required fields
	findOpts := options.Find().SetProjection(bson.M{
		"idRegisto":       1,
		"listaExemplares": 1,
		"dadosExemplar":   1,
	}).SetBatchSize(int32(*batchSize))

	cur, err := coll.Find(context.Background(), bson.M{}, findOpts)
	if err != nil {
		log.Fatalf("find error: %v", err)
	}
	defer func() {
		if err := cur.Close(context.Background()); err != nil {
			log.Printf("error closing cursor: %v", err)
		}
	}()

	updated := 0
	processed := 0

	for cur.Next(context.Background()) {
		var reg Registro
		if err := cur.Decode(&reg); err != nil {
			log.Printf("decode error: %v", err)
			continue
		}
		processed++

		newDados := buildDadosExemplar(reg.ListaExemplares)
		if newDados == reg.DadosExemplar {
			continue // already correct
		}

		if *dryRun {
			log.Printf("Would update _id=%v: dadosExemplar len %d -> %d", reg.ID, len(reg.DadosExemplar), len(newDados))
			continue
		}

		// Print the document that will be updated
		reg.DadosExemplar = newDados
		docBytes, err := json.MarshalIndent(reg, "", "  ")
		if err != nil {
			log.Printf("Error marshaling document for printing: %v", err)
		} else {
			fmt.Println("Updating document:")
			fmt.Println(string(docBytes))
		}

		uctx, ucancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, uerr := coll.UpdateByID(uctx, reg.ID, bson.M{"$set": bson.M{"dadosExemplar": newDados}})
		ucancel()
		if uerr != nil {
			log.Printf("update error for _id=%v: %v", reg.ID, uerr)
			continue
		}
		updated++
		if updated%100 == 0 {
			log.Printf("Updated %d documents so far (processed: %d)", updated, processed)
		}
	}
	if err := cur.Err(); err != nil {
		log.Printf("cursor error: %v", err)
	}

	log.Printf("Done. Processed: %d, Updated: %d", processed, updated)
}
