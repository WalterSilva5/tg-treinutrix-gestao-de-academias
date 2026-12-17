# Porte para Go — runtime único multiplataforma (Win7+ / Linux)

Motivo: o servidor Node 22 não roda em Windows 7 (últimos PCs antigos das
academias), e o binário único em Go roda em Win7 SP1 x64, Win10/11 e Linux,
com pouca memória e sem instalação de runtime — mantendo **as mesmas APIs
HTTP** e o **mesmo SQLite** (`data/painel.db`).

## Estado atual (fase 1 — núcleo operacional)

O servidor Go (`cmd/tg` + `internal/app`) já sobe, serve o PWA embutido
(`front/embed.go` + `go:embed`) e conversa com o mesmo banco do Node.

| Área | Rotas / comportamento | Estado |
|------|-----------------------|--------|
| Saúde | `GET /health`, `GET /api/health` | ✅ |
| Auth | login/logout/troca de senha, cookie HttpOnly, Bearer, `?t=` em foto, `recover-admin` (loopback), limite de tentativas, `mustChangePassword` | ✅ |
| Operadores | `GET/POST /api/users` | ✅ |
| Pessoas | `GET/POST /api/persons`, `PATCH/DELETE /api/persons/:id`, foto (GET/POST/DELETE), regras (`/api/rules`, `/api/persons/:id/rules`), filtros de escopo (aluno x equipe) | ✅ |
| Catracas | `GET/POST /api/devices`, `GET /api/device-catalog`, `PATCH/DELETE /api/devices/:id`, `test`, `heartbeat` | ✅ |
| Acesso | `POST /api/identification` (score, validade, dia/horário, dedup `logindex`, planos), `POST /api/release` (encaminha `/open` ao edge) | ✅ |
| Eventos | `GET /api/events`, `GET /api/frequency` (dias distintos) | ✅ |
| Painéis | `GET /api/overview` (KPIs, semana, movimento/hora, presentes), `GET /api/system`, `GET /api/audit` | ✅ |
| Notificações | `GET`, `evaluate`, `ack` + scheduler (backup 24h, dispositivo, sync, inativação 90d, digest, eventos) | ✅ |
| Backup | `POST/GET /api/backup` (JSON + fotos + `.db`), `POST /api/backup/restore`, retenção, automático diário | ✅ |
| Sync | `GET /api/sync`, `POST /api/sync/:id/ack` | ✅ |
| Exportação | `GET /api/export/dados` | ✅ |
| Persistência | SQLite `state` + `events` (mesmo schema/WAL), migração de `state.json` legado, autosave por mutação | ✅ |
| PWA | Arquivos embutidos (`/`, `/index.html`, `/qr.js`, `/sw.js`, manifest, `/e/<token>`, `/s/<token>`) | ✅ |
| Planos | `/api/plans` CRUD, assinaturas por pessoa, trancar/retomar/cancelar, planos no motor de decisão (limite de dias na semana) | ✅ |
| Financeiro | cobranças (gerar/pagar/cancelar), serviços avulsos, despesas, `/api/financeiro/aging`, `/fluxo`, `/eventos`, contatos, risco de evasão (`/api/retention/risks`) | ✅ |
| Eventos/sorteios | `/api/eventos` CRUD + participantes (inscrição, import, check-in, promover, duplicar, recorrência, token), `/api/sorteios` + elegíveis + sortear (peso/estoque) + histórico + entrega + reset, rotas públicas por token, agendador de sorteios | ✅ |
| Aulas | `/api/classes` CRUD, reserva do aluno, lista de espera, check-in, `/api/me/classes` | ✅ |
| Ficha do aluno | `/api/persons/:id/historico` (ficha, timeline, resumo, pesos, cobranças, reservas) | ✅ |
| Relatórios | `/api/relatorios/eventos`, `/financeiro`, `/geral` em JSON/CSV/PDF (gerador PDF mínimo embutido), exports de evento e resultado de sorteio em CSV/PDF | ✅ |
| Importação | `/api/persons/import`, `/api/imports`, `/api/imports/:id`, relatório CSV | ⏳ |
| Facial | `/api/facial/users` (cadastro feito no leitor), `/api/facial/unknown` (+ foto), `/api/me/eventos` (inscrever/cancelar do aluno) | ✅ |
| Descoberta | `/api/devices/discover` (varredura /24 privada), `/api/devices/:id/diagnostics`, `/api/devices/:id/restart` (bridge) | ✅ |
| Retenção | limpeza automática LGPD (eventos, externos anonimizados, eventos sociais, fotos, rostos desconhecidos) + scheduler | ✅ |
| Edge | reescrita do edge em Go (`serve` + `edge` no mesmo binário) | ⏳ (segue Node + bridge C#) |

O servidor **Node continua sendo o principal** até a paridade total; o
instalador e os scripts Windows ainda usam Node. O Go já pode ser testado em
paralelo apontando para uma cópia do `painel.db`.

## Interoperabilidade com o Node (já validada)

- **Banco:** Go abre o `painel.db` criado pelo Node e vice-versa (snapshot JSON
  em `state` + eventos na tabela `events`).
- **Senhas:** `scrypt$<salt hex>$<hash hex>` com o salt passado como string hex
  (igual ao `crypto.scryptSync` do Node) — hashes gerados por um lado validam
  no outro.
- **Tokens:** HMAC-SHA256 base64url com os mesmos campos (`sub`, `perfil`,
  `nome`, `ver`, `epoch`, `exp` em ms) — token emitido pelo Node é aceito pelo
  Go e vice-versa.
- **JSON:** chaves e formatos iguais nas rotas portadas (inclusive `null` em
  campos opcionais e arrays vazios).

## Como rodar

```bash
# Linux (teste rápido em porta alternativa e dados temporários)
DATA_DIR=/tmp/tg-data API_PORT=3101 go run ./cmd/tg

# Binário já compilado
DATA_DIR=/tmp/tg-data API_PORT=3101 ./dist/go/tg-treinutrix-linux-amd64
```

Variáveis de ambiente: as mesmas do servidor Node (`API_PORT`, `DATA_DIR`,
`DB_FILE`, `PHOTO_DIR`, `BACKUP_DIR`, `AUTH_SECRET`, `SEED_ADMIN_PASSWORD`,
`SEED_DEMO`, `MIN_SCORE`, `EDGE_URL`, ...).

## Builds

| Alvo | Toolchain | Comando |
|------|-----------|---------|
| Win7 SP1 x64 → Win11 | Go 1.20.14 (último com Win7) | `GOTOOLCHAIN=go1.20.14 GOOS=windows GOARCH=amd64 go build -o dist/go/tg-treinutrix-win7-x64.exe ./cmd/tg` |
| Win10/11 x64 (com patches) | Go atual | `GOOS=windows GOARCH=amd64 go build -o dist/go/tg-treinutrix-modern-win-x64.exe ./cmd/tg` |
| Linux x64 | Go 1.20.14 | `GOTOOLCHAIN=go1.20.14 GOOS=linux GOARCH=amd64 go build -o dist/go/tg-treinutrix-linux-amd64 ./cmd/tg` |
| Linux x64 (moderno) | Go atual | `GOOS=linux GOARCH=amd64 go build -o dist/go/tg-treinutrix-modern-linux-amd64 ./cmd/tg` |

Os scripts `scripts/build-go.sh` e `scripts/build-go.cmd` geram os quatro.
Dependências fixadas para compilar nas duas toolchains (`modernc.org/sqlite`
v1.21.1, `golang.org/x/crypto` v0.14.0, `go-strftime` v0.1.9, `mathutil`
v1.6.0). **Não** rodar `go get -u`/atualizar deps sem revalidar Go 1.20: versões
novas exigem Go 1.21+ e quebram o build do Win7.

## Testes

```bash
GOTOOLCHAIN=go1.20.14 go test ./internal/...
go test ./internal/...            # toolchain atual
node --test                       # suíte do servidor Node (referência)
```

Os testes Go cobrem decisão de acesso, auth/cripto (incluindo hash gerado pelo
Node), dispositivos, HTTP (login, cadastro, identificação, dedup, escopo do
aluno, sync, backup/restore, dispositivos, overview/frequência, persistência
entre reinícios).

## Próximos passos para completar a paridade

1. Portar `imports` (pessoas em lote: `/api/persons/import`, `/api/imports*`).
2. Portar as rotas correspondentes em `internal/app` (mesmos handlers/validações).
3. Criar suíte de contrato black-box (mesmas requisições contra Node e Go) e
   rodar nas duas implementações até 100% das rotas.
4. Reescrever o edge em Go (`tg edge`: WebSocket facial, EasyInner via bridge
   C# em TCP, controlador HTTP, simulador) — hoje o edge é Node.
5. Trocar instalador/scripts para o binário Go, remover o Node do pacote e
   homologar em Win7 x64 real e Linux.
