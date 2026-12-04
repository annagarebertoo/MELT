package main

import (
	"context"
	"time"
)

// ocupacionDia precarga de una sola vez lo que horarioOcupado consultaría
// intervalo por intervalo. Con PostgreSQL remoto (Supabase, ~200 ms por
// consulta) las ~5 consultas por intervalo de 15 minutos superaban el límite de
// 5 s de /disponibilidad; así el costo es un número fijo de consultas por día.
// Las reglas de ocupado replican exactamente horarioOcupado y
// categoriaOcupadaCliente, que siguen usándose para verificar un solo horario.
type ocupacionDia struct {
	s                  *servidorReservas
	ctx                context.Context
	categoriaID        string
	verificarCliente   bool
	turnosProfesional  []turno
	minutosProfesional []int64
	minutosCliente     []int64
	turnosCliente      []turno
	carritosCliente    []bloqueoCarrito
	categorias         map[string]string // tratamientoId -> categoriaId resuelta en Catálogo
}

func (s *servidorReservas) precargarOcupacionDia(ctx context.Context, profesionalID, clienteID, categoriaID string, desde, hasta time.Time) (*ocupacionDia, error) {
	ahora := time.Now().UTC()
	minDesde, minHasta := desde.UTC().Unix()/60, hasta.UTC().Unix()/60
	o := &ocupacionDia{s: s, ctx: ctx, categoriaID: categoriaID, verificarCliente: clienteID != "" && categoriaID != "", categorias: map[string]string{}}
	var err error
	if o.turnosProfesional, err = s.pg.turnosProfesionalEnRango(ctx, profesionalID, desde, hasta); err != nil {
		return nil, err
	}
	if o.minutosProfesional, err = s.pg.minutosBloqueadosProfesional(ctx, profesionalID, minDesde, minHasta, ahora); err != nil {
		return nil, err
	}
	if !o.verificarCliente {
		return o, nil
	}
	if o.minutosCliente, err = s.pg.minutosBloqueadosClienteCategoria(ctx, clienteID, categoriaID, minDesde, minHasta, ahora); err != nil {
		return nil, err
	}
	if o.turnosCliente, err = s.pg.turnosClienteEnRango(ctx, clienteID, desde, hasta); err != nil {
		return nil, err
	}
	if o.carritosCliente, err = s.pg.carritosClienteEnRango(ctx, clienteID, "pendiente_pago", desde, hasta, ahora); err != nil {
		return nil, err
	}
	return o, nil
}

// ocupado responde en memoria lo mismo que horarioOcupado para [inicio, fin).
func (o *ocupacionDia) ocupado(inicio, fin time.Time) (bool, error) {
	for _, t := range o.turnosProfesional {
		if seSuperponen(t.Inicio, t.Fin, inicio, fin) {
			return true, nil
		}
	}
	minInicio, minFin := inicio.UTC().Unix()/60, fin.UTC().Unix()/60
	if hayMinutoEnRango(o.minutosProfesional, minInicio, minFin) {
		return true, nil
	}
	if !o.verificarCliente {
		return false, nil
	}
	if hayMinutoEnRango(o.minutosCliente, minInicio, minFin) {
		return true, nil
	}
	for _, t := range o.turnosCliente {
		if !seSuperponen(t.Inicio, t.Fin, inicio, fin) {
			continue
		}
		if conflicto, err := o.mismaCategoria(t.CategoriaID, t.TratamientoID); err != nil || conflicto {
			return conflicto, err
		}
	}
	for _, c := range o.carritosCliente {
		if !seSuperponen(c.Inicio, c.Fin, inicio, fin) {
			continue
		}
		if conflicto, err := o.mismaCategoria(c.CategoriaID, c.TratamientoID); err != nil || conflicto {
			return conflicto, err
		}
	}
	return false, nil
}

// mismaCategoria resuelve la categoría en Catálogo cuando falta, una sola vez por tratamiento.
func (o *ocupacionDia) mismaCategoria(categoriaID, tratamientoID string) (bool, error) {
	if categoriaID == "" {
		if cached, ok := o.categorias[tratamientoID]; ok {
			categoriaID = cached
		} else {
			t, _, err := o.s.obtenerTratamiento(o.ctx, tratamientoID)
			if err != nil {
				return false, err
			}
			o.categorias[tratamientoID] = t.CategoriaID
			categoriaID = t.CategoriaID
		}
	}
	return categoriaID == o.categoriaID, nil
}

// seSuperponen replica la condición SQL `inicio < $fin and fin > $inicio`.
func seSuperponen(inicioA, finA, inicioB, finB time.Time) bool {
	return inicioA.Before(finB) && finA.After(inicioB)
}

func hayMinutoEnRango(minutos []int64, desde, hasta int64) bool {
	for _, m := range minutos {
		if m >= desde && m < hasta {
			return true
		}
	}
	return false
}

// rangoBloques devuelve el tramo del día que cubren los bloques de la agenda.
func rangoBloques(base time.Time, bloques []bloqueAgenda) (time.Time, time.Time) {
	desde, hasta := -1, -1
	for _, bloque := range bloques {
		inicio, _ := parseHora(bloque.Inicio)
		fin, _ := parseHora(bloque.Fin)
		if desde < 0 || inicio < desde {
			desde = inicio
		}
		if fin > hasta {
			hasta = fin
		}
	}
	return base.Add(time.Duration(desde) * time.Minute), base.Add(time.Duration(hasta) * time.Minute)
}
