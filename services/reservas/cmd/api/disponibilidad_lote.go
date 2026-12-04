package main

import (
	"context"
	"time"
)

// estadosQueOcupanAgenda son los estados de turno que la restricción de
// exclusión de PostgreSQL (turnos_profesional_id_tstzrange_excl) trata como
// ocupados. Un turno completado libera sus bloqueos pero sigue ocupando el
// horario: si la disponibilidad lo ignorara, el pago se aprobaría y la
// confirmación fallaría al insertar el turno.
//
// ocupacionDia reúne en pocas consultas todo lo que horarioOcupado consultaría
// franja por franja, para que la disponibilidad de un día no dependa de la
// latencia de la base multiplicada por la cantidad de franjas.
type ocupacionDia struct {
	turnosProfesional  []turno
	minutosProfesional []int64
	minutosCategoria   []int64
	rangosCategoria    [][2]time.Time
}

func (p *postgresStore) minutosBloqueados(ctx context.Context, filtro string, args ...any) ([]int64, error) {
	rows, err := p.runner(ctx).QueryContext(ctx, `select minuto from bloqueos_turnos where `+filtro, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var m int64
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *servidorReservas) cargarOcupacionDia(ctx context.Context, profesionalID, clienteID, categoriaID string, desde, hasta time.Time) (ocupacionDia, error) {
	var o ocupacionDia
	ahora := time.Now().UTC()
	mDesde, mHasta := desde.UTC().Unix()/60, hasta.UTC().Unix()/60
	rows, err := s.pg.runner(ctx).QueryContext(ctx, turnoJSON+` where profesional_id=$1 and estado in ('confirmado','pendiente','completado') and inicio<$3 and fin>$2) x`, profesionalID, desde, hasta)
	if err != nil {
		return o, err
	}
	if o.turnosProfesional, err = decodeSQLRows[turno](rows); err != nil {
		return o, err
	}
	if o.minutosProfesional, err = s.pg.minutosBloqueados(ctx, `profesional_id=$1 and minuto >= $2 and minuto < $3 and (expira_en is null or expira_en>$4)`, profesionalID, mDesde, mHasta, ahora); err != nil {
		return o, err
	}
	if clienteID == "" || categoriaID == "" {
		return o, nil
	}
	if o.minutosCategoria, err = s.pg.minutosBloqueados(ctx, `cliente_id=$1 and categoria_id=$2 and minuto >= $3 and minuto < $4 and (expira_en is null or expira_en>$5)`, clienteID, categoriaID, mDesde, mHasta, ahora); err != nil {
		return o, err
	}
	categorias := map[string]string{}
	categoriaDe := func(cat, tratamientoID string) (string, error) {
		if cat != "" {
			return cat, nil
		}
		if c, ok := categorias[tratamientoID]; ok {
			return c, nil
		}
		t, _, e := s.obtenerTratamiento(ctx, tratamientoID)
		if e != nil {
			return "", e
		}
		categorias[tratamientoID] = t.CategoriaID
		return t.CategoriaID, nil
	}
	turnosCliente, err := s.pg.turnosClienteEnRango(ctx, clienteID, desde, hasta)
	if err != nil {
		return o, err
	}
	for _, t := range turnosCliente {
		cat, e := categoriaDe(t.CategoriaID, t.TratamientoID)
		if e != nil {
			return o, e
		}
		if cat == categoriaID {
			o.rangosCategoria = append(o.rangosCategoria, [2]time.Time{t.Inicio, t.Fin})
		}
	}
	carritos, err := s.pg.carritosClienteEnRango(ctx, clienteID, "pendiente_pago", desde, hasta, ahora)
	if err != nil {
		return o, err
	}
	for _, c := range carritos {
		cat, e := categoriaDe(c.CategoriaID, c.TratamientoID)
		if e != nil {
			return o, e
		}
		if cat == categoriaID {
			o.rangosCategoria = append(o.rangosCategoria, [2]time.Time{c.Inicio, c.Fin})
		}
	}
	return o, nil
}

// ocupado aplica en memoria las mismas reglas que horarioOcupado.
func (o ocupacionDia) ocupado(inicio, fin time.Time) bool {
	for _, t := range o.turnosProfesional {
		if t.Inicio.Before(fin) && t.Fin.After(inicio) {
			return true
		}
	}
	mi, mf := inicio.UTC().Unix()/60, fin.UTC().Unix()/60
	for _, m := range o.minutosProfesional {
		if m >= mi && m < mf {
			return true
		}
	}
	for _, m := range o.minutosCategoria {
		if m >= mi && m < mf {
			return true
		}
	}
	for _, r := range o.rangosCategoria {
		if r[0].Before(fin) && r[1].After(inicio) {
			return true
		}
	}
	return false
}
