<h1 align="center">whatsapp-go</h1>

<p align="center">Seu WhatsApp dentro da IA: um servidor MCP pequeno, no seu próprio computador, que lê, busca e responde mensagens pela claude.ai ou por qualquer cliente MCP.</p>

<p align="center">
  <a href="CHANGELOG.md">Novidades</a> ·
  <a href="CONTRIBUTING.md">Contribuir</a> ·
  <a href="https://github.com/sponsors/FernandoWahl">Apoiar ❤️</a> ·
  <a href="README.en.md">English</a>
</p>

![Painel com uma conversa de exemplo: áudio com forma de onda e transcrição](docs/painel.png)

## O que faz

- **Lê e busca** em todo o histórico que o WhatsApp entrega ao parear, pelo texto ou pelo nome da conversa.
- **Envia mensagens**, fotos e documentos, na hora, e textos no horário marcado; e, no conjunto completo, cria grupos e gerencia participantes.
- **Abre mídias**: fotos, figurinhas, PDFs e arquivos de texto.
- **Transcreve áudios** no próprio servidor, com o Whisper. O texto entra na busca.
- **Painel web** para parear, ler as conversas e controlar quem tem acesso.
- **Backup pelo painel**: cópias diárias e um arquivo protegido por senha para baixar e restaurar.
- **Login embutido** (OAuth 2.0 com PKCE), sem serviço externo.

É um único programa em Go com SQLite. Em uso, ocupa cerca de 30 MB de memória; a transcrição, que é opcional, usa perto de 600 MB só enquanto trabalha.

> [!WARNING]
> Este projeto não é do WhatsApp nem da Meta. Ele se conecta como um aparelho vinculado, por meio da biblioteca não oficial [whatsmeow](https://github.com/tulir/whatsmeow). Isso pode contrariar os termos do WhatsApp e levar ao bloqueio da conta. Use por sua conta e risco.

## Instalar

Você precisa do Docker com o Compose.

```sh
git clone https://github.com/FernandoWahl/whatsapp-go.git
cd whatsapp-go
docker compose up -d
```

1. Abra http://localhost:9200 e crie a senha. **Faça isso logo:** quem abrir primeiro vira o dono.
2. Em **Pareamento**, leia o QR code com o celular, em *Aparelhos conectados*.
3. Espere o histórico baixar. O andamento aparece na **Visão geral**.

A imagem é baixada pronta, para Intel/AMD e ARM. Para atualizar:

```sh
git pull
docker compose pull whatsapp-go
docker compose up -d
```

## Conectar à claude.ai

A claude.ai precisa alcançar o servidor pela internet, com HTTPS. Coloque-o atrás de um proxy ou túnel (Caddy, nginx, Cloudflare Tunnel) e informe o endereço público:

```sh
ISSUER=https://wa.exemplo.com docker compose up -d
```

Depois, na claude.ai, adicione um conector personalizado com o endereço `https://wa.exemplo.com/mcp` e entre com a sua senha. Clientes sem OAuth podem usar o token gerado na **Visão geral**.

## Transcrever áudios

```sh
TRANSCRIBER_URL=http://transcriber:9300 docker compose --profile transcription up -d
```

Por padrão, os áudios não saem do servidor. Há um modo opcional que refaz o texto com o Google, com resultado melhor:

```sh
docker compose exec transcriber agy login --no-browser
```

Depois do login, escolha **com Google** na **Visão geral**. Nesse modo, **todos os áudios guardados e os novos vão para o Google**, inclusive os de outras pessoas, e contam na cota da sua conta do Antigravity.

## Ferramentas do MCP

| Ferramenta | O que faz | Conjunto |
|---|---|---|
| `list_chats` | Lista conversas, por nome, favoritas ou à espera de resposta | mínimo |
| `get_messages` | Lê uma conversa | mínimo |
| `search_messages` | Busca em todas as mensagens, ou lista as que chegaram desde uma data | mínimo |
| `get_media` | Abre foto, PDF ou arquivo de texto | mínimo |
| `get_profile` | Mostra foto e dados de uma pessoa ou grupo | mínimo |
| `send_message` | Envia uma mensagem de texto, citando outra se quiser | mínimo |
| `send_file` | Envia uma foto ou documento | mínimo |
| `schedule_message` | Agenda uma mensagem de texto | mínimo |
| `list_scheduled` | Lista as mensagens agendadas | mínimo |
| `cancel_scheduled` | Cancela uma mensagem agendada | mínimo |
| `react_to_message` | Reage a uma mensagem com um emoji | mínimo |
| `create_group` | Cria um grupo | completo |
| `update_group_participants` | Adiciona, remove, promove ou rebaixa participantes | completo |

O conjunto é escolhido na **Visão geral**.

## Configuração

| Variável | Padrão | Para que serve |
|---|---|---|
| `ISSUER` | `http://localhost:9200` | Endereço público do serviço |
| `ADDR` | `0.0.0.0:9200` | Onde ele escuta |
| `DB_PATH` | `/data/wa.db` | Arquivo do banco |
| `TRANSCRIBER_URL` | vazio | Endereço do transcritor; vazio desliga a transcrição |
| `WHISPER_MODEL` | `small` | Modelo do Whisper (no transcritor) |
| `AGY_MODEL` | `gemini-4-neon-low` | Modelo do Google (no transcritor) |

Esqueceu a senha? Rode o comando, digite a nova e tecle Enter (ela aparece na tela). Isso também encerra as sessões e corta os aplicativos autorizados e o token fixo, que precisam ser conectados de novo:

```sh
docker compose exec whatsapp-go /whatsapp-go set-password
```

## Seus dados

- Tudo fica no volume `data`: mensagens, arquivos e a sessão do WhatsApp. **Não há criptografia em disco**, e quem tiver esse volume tem acesso à sua conta. Proteja-o.
- **Backup:** na página Backup do painel, baixe um arquivo com mensagens e mídias, protegido por senha, e guarde-o fora do servidor. As cópias diárias ficam no próprio volume e só têm as mensagens. Restaurar acrescenta o que falta, sem apagar nada. A conexão com o WhatsApp não vai no arquivo: em uma instalação nova, pareie de novo.
- O que a IA lê pelo conector vai para o provedor dela. Para deixar uma conversa de fora, abra-a em **Mensagens** e use **Bloquear para a IA**. O bloqueio é da conversa, não da pessoa: o que ela escreve em grupos liberados continua visível.
- O WhatsApp apaga os arquivos do servidor dele depois de algumas semanas. Por isso o serviço guarda os dos últimos 31 dias e os novos: tudo das conversas diretas, só áudios e documentos dos grupos.

## Desenvolver

```sh
go test ./...
DB_PATH=./data/wa.db ADDR=127.0.0.1:9200 go run .
```

A leitura de PDFs usa o `poppler` (`brew install poppler` ou `apt install poppler-utils`). O código está em `internal/`: `wa` fala com o WhatsApp, `store` guarda, `mcp` expõe as ferramentas, `backup` copia e restaura, `oauth` e `owner` cuidam do acesso, e `web` e `ui` fazem o painel.

## Apoie o projeto

O whatsapp-go é gratuito e feito no meu tempo livre. Se ele é útil para você, considere [patrocinar pelo GitHub Sponsors](https://github.com/sponsors/FernandoWahl). Obrigado!

## Licença

[MIT-0](LICENSE): copie, modifique, redistribua e venda, sem pedir e sem dar crédito.

Isso vale para o código deste repositório. As bibliotecas têm as próprias licenças, e uma delas, a [libsignal](https://github.com/tulir/libsignal-protocol-go), é GPL 3. Quem **distribuir o programa compilado** ou a imagem Docker precisa cumprir a GPL, o que inclui oferecer o código-fonte completo. Usar no seu próprio servidor não exige nada.

A imagem publicada traz as licenças em `/usr/share/licenses/whatsapp-go`. O código-fonte de cada versão está na tag de mesmo número deste repositório, e `go mod vendor` baixa o das bibliotecas, nas versões exatas do `go.sum`.
