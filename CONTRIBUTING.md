# Como contribuir

Pull requests são bem-vindos, em português ou inglês. Para mudanças grandes, abra uma issue antes e combine a ideia.

- **Licença:** ao enviar uma contribuição, você a libera sob a [MIT-0](LICENSE), a mesma do projeto. Não há termo a assinar.
- **Testes:** correção de bug e regra nova vêm com teste. Antes do pull request, rode `gofmt -l .`, `go vet ./...`, `go test ./...` e `python3 transcriber/server_test.py`.
- **Commits:** [Conventional Commits](https://www.conventionalcommits.org/pt-br/), em inglês.
- **Idioma:** comentários do código em inglês; textos do painel e das ferramentas em português.
- **Dados reais:** nunca envie mensagens, telefones, bancos ou capturas de conversas de verdade, nem em testes e issues.

## Lançar uma versão

1. Mude o número em `internal/version/version.go` ([semver](https://semver.org/lang/pt-BR/)).
2. Descreva a versão no topo do `CHANGELOG.md`; um teste confere se os números batem.
3. Faça o commit, crie a tag `v` + número e envie os dois. O GitHub testa e publica a imagem no `ghcr.io` e no Docker Hub.
