package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
	"github.com/FernandoWahl/whatsapp-go/internal/wa"
)

func addScheduleTools(s *server.MCPServer, db *store.DB, w *wa.WA, guard func(string, toolFunc) server.ToolHandlerFunc) {
	s.AddTool(
		mcp.NewTool("schedule_message",
			writes("Agendar mensagem", false),
			mcp.WithDescription("Agenda uma mensagem de texto para ser enviada sozinha, em nome do dono, no horário marcado. Confirme antes destinatário, texto, data e hora com o usuário. Se o serviço estiver fora do ar no horário, ela ainda sai com até 1 hora de atraso; depois disso não é enviada e aparece como failed. Não envia arquivos nem se repete. Devolve o id, usado em cancel_scheduled."),
			mcp.WithString("to", mcp.Required(), mcp.Description("chat_jid da conversa (preferível) ou número só com dígitos, com DDI e DDD: 5511999999999")),
			mcp.WithString("text", mcp.Required(), mcp.Description("Texto exato a enviar. Aceita a formatação do WhatsApp: *negrito*, _itálico_")),
			mcp.WithString("send_at", mcp.Required(), mcp.Description("Data e hora do envio, no horário de São Paulo: 2026-12-31T09:00. Se o usuário não disser a hora, pergunte")),
		),
		guard(scopeSend, func(ctx context.Context, args map[string]any) (any, error) {
			to, text, when := getStr(args, "to"), getStr(args, "text"), getStr(args, "send_at")
			if to == "" || text == "" || when == "" {
				return nil, errors.New("to, text e send_at são obrigatórios")
			}
			at, err := getTime(args, "send_at")
			if err != nil {
				return nil, err
			}
			if !strings.Contains(when, ":") {
				return nil, errors.New("send_at precisa da hora, como 2026-12-31T09:00")
			}
			m, err := w.Schedule(to, text, time.Unix(at, 0))
			if err != nil {
				return nil, err
			}
			return map[string]any{"scheduled": true, "id": m.ID, "to_name": w.ChatName(ctx, m.ChatJID), "send_at": tsStr(m.SendAt)}, nil
		}),
	)

	s.AddTool(
		mcp.NewTool("list_scheduled",
			reads("Listar agendadas"),
			mcp.WithDescription("Lista as mensagens agendadas que ainda vão sair e as dos últimos 7 dias, com o resultado em state: pending (vai sair), sent (enviada), failed (não saiu; o motivo está em error) ou canceled."),
		),
		guard(scopeRead, func(ctx context.Context, _ map[string]any) (any, error) {
			list, err := db.ListScheduled(time.Now().AddDate(0, 0, -7).Unix())
			if err != nil {
				return nil, err
			}
			blocked, err := w.BlockedAddresses(ctx)
			if err != nil {
				return nil, err
			}
			out := []map[string]any{}
			for _, m := range list {
				if slices.Contains(blocked, m.ChatJID) {
					continue
				}
				out = append(out, map[string]any{
					"id": m.ID, "to": m.ChatJID, "to_name": w.ChatName(ctx, m.ChatJID), "text": m.Text,
					"send_at": tsStr(m.SendAt), "state": m.State, "error": m.Error,
				})
			}
			return out, nil
		}),
	)

	s.AddTool(
		mcp.NewTool("cancel_scheduled",
			writes("Cancelar agendada", false),
			mcp.WithDescription("Cancela uma mensagem agendada que ainda não saiu. Para mudar texto ou horário, cancele e agende de novo."),
			mcp.WithNumber("id", mcp.Required(), mcp.Description("id devolvido por schedule_message ou list_scheduled")),
		),
		guard(scopeSend, func(_ context.Context, args map[string]any) (any, error) {
			id, ok := args["id"].(float64)
			if !ok {
				return nil, errors.New("id é obrigatório")
			}
			done, err := db.CancelScheduled(int64(id))
			if err != nil {
				return nil, err
			}
			if !done {
				return nil, fmt.Errorf("não há mensagem pendente com o id %d", int64(id))
			}
			return map[string]any{"canceled": true}, nil
		}),
	)
}
