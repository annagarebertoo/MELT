package main

// L1 — /disponibilidad con precarga del día debe devolver exactamente los mismos
// horarios que la verificación anterior, intervalo por intervalo, con horarioOcupado.
// Ejecutar con scripts/test-consistencia-integracion.sh l1 (PostgreSQL descartable).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"testing"
	"time"
)

// horariosConsultaPorHorario es la versión anterior del bucle de disponibilidad:
// una llamada a horarioOcupado (varias consultas SQL) por cada intervalo de 15 minutos.
func horariosConsultaPorHorario(t *testing.T, f *fixtureConsistencia, profesionalID, clienteID, tratamientoID string) []string {
	t.Helper()
	ctx := context.Background()
	tratamiento, _, err := f.s.obtenerTratamiento(ctx, tratamientoID)
	if err != nil {
		t.Fatal(err)
	}
	agenda, err := f.s.obtenerAgenda(ctx, profesionalID, int(f.dia.Weekday()), true)
	if err != nil {
		t.Fatal(err)
	}
	bloques, ok := bloquesAgendaValidados(agenda)
	if !ok {
		t.Fatal("agenda inválida en el fixture")
	}
	slots := []string{}
	for _, bloque := range bloques {
		startMin, _ := parseHora(bloque.Inicio)
		endMin, _ := parseHora(bloque.Fin)
		for m := primerIntervaloDe15Minutos(startMin); m+tratamiento.DuracionMinutos <= endMin; m += 15 {
			start := f.dia.Add(time.Duration(m) * time.Minute)
			end := start.Add(time.Duration(tratamiento.DuracionMinutos) * time.Minute)
			ocupado, err := f.s.horarioOcupado(ctx, profesionalID, clienteID, tratamiento.CategoriaID, start, end)
			if err != nil {
				t.Fatal(err)
			}
			if !ocupado && start.After(time.Now()) {
				slots = append(slots, start.Format("15:04"))
			}
		}
	}
	return slots
}

func TestL1DisponibilidadPrecargadaCoincideConConsultaPorHorario(t *testing.T) {
	f := nuevoFixtureConsistencia(t)

	// Un día con cada tipo de ocupación que revisa horarioOcupado:
	// retención de otro cliente sobre el profesional (bloqueo del profesional).
	f.retenerOK(t, "cliente-b", profesionalL1, facialL1, f.horario(10, 0))
	// retención propia de la misma categoría con otro profesional (bloqueo y carrito del cliente).
	f.retenerOK(t, "cliente-a", profesionalL1b, facialL1, f.horario(14, 0))
	// turno confirmado del profesional, de otro cliente.
	insertarTurnoConfirmado(t, f, "turno-prof", "cliente-c", profesionalL1, masajeL1, "cat-masaje", f.horario(16, 0), 45)
	// turno confirmado propio sin categoría guardada: obliga a resolverla en Catálogo.
	insertarTurnoConfirmado(t, f, "turno-cliente", "cliente-a", profesionalL1b, facialL1, "", f.horario(18, 0), 60)

	type consulta struct{ cliente, rol string }
	consultas := []consulta{{"cliente-a", "cliente"}, {"cliente-b", "cliente"}, {"admin-1", "administrador"}}
	fecha := f.dia.Format("2006-01-02")
	for _, q := range consultas {
		for _, prof := range []string{profesionalL1, profesionalL1b} {
			for _, trat := range []string{facialL1, masajeL1} {
				clienteID := ""
				if q.rol == "cliente" {
					clienteID = q.cliente
				}
				esperado := horariosConsultaPorHorario(t, f, prof, clienteID, trat)

				params := url.Values{"profesionalId": {prof}, "tratamientoId": {trat}, "fecha": {fecha}}
				res := integrationRequestAs(f.router, http.MethodGet, "/disponibilidad?"+params.Encode(), "", q.cliente, q.rol)
				if res.Code != http.StatusOK {
					t.Fatalf("%s %s %s: status=%d body=%s", q.cliente, prof, trat, res.Code, res.Body.String())
				}
				var out struct {
					Horarios []string `json:"horarios"`
				}
				if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(out.Horarios, esperado) {
					t.Errorf("%s %s %s: precarga=%v\nconsulta por horario=%v", q.cliente, prof, trat, out.Horarios, esperado)
				}
			}
		}
	}

	// El escenario no es trivial: cada regla excluye su horario para cliente-a con facial en profesionalL1.
	ocupados := horariosConsultaPorHorario(t, f, profesionalL1, "cliente-a", facialL1)
	for _, hora := range []string{"10:00", "14:00", "16:00", "18:00"} {
		if slices.Contains(ocupados, hora) {
			t.Errorf("el escenario debía ocupar %s y quedó libre: %v", hora, ocupados)
		}
	}
	if !slices.Contains(ocupados, "12:00") {
		t.Errorf("12:00 debía quedar libre: %v", ocupados)
	}
}

func insertarTurnoConfirmado(t *testing.T, f *fixtureConsistencia, id, clienteID, profesionalID, tratamientoID, categoriaID string, inicio time.Time, minutos int) {
	t.Helper()
	var categoria any
	if categoriaID != "" {
		categoria = categoriaID
	}
	_, err := f.db.Exec(`insert into turnos (id, cliente_id, profesional_id, tratamiento_id, categoria_id, inicio, fin, estado)
		values ($1, $2, $3, $4, $5, $6, $7, 'confirmado')`, id, clienteID, profesionalID, tratamientoID, categoria, inicio, inicio.Add(time.Duration(minutos)*time.Minute))
	if err != nil {
		t.Fatal(fmt.Errorf("insertar turno %s: %w", id, err))
	}
}
