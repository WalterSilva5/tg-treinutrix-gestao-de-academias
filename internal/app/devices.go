package app

import (
	"errors"
	"strconv"
	"strings"
)

// Catálogo de catracas/controladores suportados (espelha api/src/devices.js).
type DriverInfo struct {
	ID         string   `json:"id"`
	Nome       string   `json:"nome"`
	Fabricante string   `json:"fabricante"`
	Modelos    []string `json:"modelos"`
	Requisitos string   `json:"requisitos"`
	Transporte string   `json:"transporte"`
	Facial     string   `json:"facial"`
}

var driverOrder = []string{"topdata_easyinner", "topdata_facial_ws", "generic_http", "simulator"}

var drivers = map[string]DriverInfo{
	"topdata_easyinner": {
		ID: "topdata_easyinner", Nome: "Topdata EasyInner (DLL)", Fabricante: "Topdata",
		Modelos:    []string{"Fit 4", "Revolution 4", "Box 4", "PNE 4"},
		Requisitos: "Windows + EasyInner.dll (Portal do Integrador)",
		Transporte: "TCP/IP + DLL", Facial: "Leitor facial integrado ou via SDK Facial (WebSocket)",
	},
	"topdata_facial_ws": {
		ID: "topdata_facial_ws", Nome: "Topdata Leitor Facial (WebSocket)", Fabricante: "Topdata",
		Modelos:    []string{"Leitor Facial F4", "T4", "T4-50k"},
		Requisitos: "Windows ou Linux; servidor WebSocket",
		Transporte: "WebSocket", Facial: "Cadastro de fotos e evento de reconhecimento",
	},
	"generic_http": {
		ID: "generic_http", Nome: "Controlador HTTP genérico", Fabricante: "Compatível",
		Modelos:    []string{"Relé TCP/HTTP", "Controlador de acesso HTTP", "Porta giratória com API"},
		Requisitos: "Endpoint HTTP na rede local",
		Transporte: "HTTP (POST /open)", Facial: "Qualquer leitor que envie o identificador ao controlador",
	},
	"simulator": {
		ID: "simulator", Nome: "Simulador (sem hardware)", Fabricante: "—",
		Modelos:    []string{"Ambiente de testes"},
		Requisitos: "Nenhum", Transporte: "Local", Facial: "Evento simulado",
	},
}

const driverPadrao = "topdata_easyinner"

func driverValido(driver string) bool {
	_, ok := drivers[driver]
	return ok
}

func catalogo() []DriverInfo {
	out := make([]DriverInfo, 0, len(driverOrder))
	for _, id := range driverOrder {
		out = append(out, drivers[id])
	}
	return out
}

// normalizarDevice valida e monta os campos do equipamento (não grava).
func normalizarDevice(input Obj) (*Device, error) {
	driver := sget(input, "driver")
	if driver == "" {
		driver = driverPadrao
	}
	if !driverValido(driver) {
		return nil, errors.New("driver não suportado")
	}
	nome := strings.TrimSpace(sget(input, "nome"))
	if nome == "" {
		return nil, errors.New("nome é obrigatório")
	}
	info := drivers[driver]
	modelo := strings.TrimSpace(sget(input, "modelo"))
	if modelo == "" {
		modelo = info.Modelos[0]
	}
	ip := strings.TrimSpace(sget(input, "ip"))
	porta := int(fget(input, "porta"))
	if porta == 0 {
		if driver == "generic_http" {
			porta = 80
		} else {
			porta = 3570
		}
	}
	if driver != "simulator" && ip == "" {
		return nil, errors.New("informe o IP do equipamento")
	}
	if ip == "" {
		ip = "127.0.0.1"
	}
	fabricante := strings.TrimSpace(sget(input, "fabricante"))
	if fabricante == "" {
		fabricante = info.Fabricante
	}
	var endpoint *string
	if e := strings.TrimSpace(sget(input, "endpoint")); e != "" {
		endpoint = strPtr(e)
	} else if driver == "generic_http" {
		endpoint = strPtr("http://" + ip + ":" + strconv.Itoa(porta) + "/open")
	}
	return &Device{
		Nome: nome, Driver: driver, Modelo: modelo, Fabricante: fabricante,
		IP: ip, Porta: porta, Endpoint: endpoint,
	}, nil
}
