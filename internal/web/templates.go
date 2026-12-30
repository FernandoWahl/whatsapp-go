package web

import (
	"html/template"

	"github.com/FernandoWahl/whatsapp-go/internal/ui"
)

func tmpl(name, html string) *template.Template {
	return template.Must(template.New(name).Parse(html))
}

const errBox = `{{if .Error}}<div class="err" role="alert">{{.Error}}</div>{{end}}`

var setupTmpl = tmpl("setup", ui.Doc("Criar conta", `
<div class="stack" style="max-width:468px">
 <div style="display:flex;align-items:center;gap:12px">
  <div class="logo" style="width:44px;height:44px;border-radius:12px">`+ui.Icon("logo", "24")+`</div>
  <div><div style="font-weight:700;font-size:16px">WhatsApp MCP</div><div class="mono" style="font-size:12px;color:var(--muted)">{{.Host}}</div></div>
 </div>
 <div class="card big">
  <span class="chip">Configuração única</span>
  <h1 style="margin:16px 0 8px;font-size:27px;line-height:1.15">Crie a conta dona</h1>
  <p class="sub" style="margin:0 0 24px;font-size:14.5px">Este é o primeiro acesso. A senha que você definir aqui é a do único dono do serviço e protege a configuração, o pareamento do WhatsApp e suas mensagens. Isso só acontece uma vez.</p>
  `+errBox+`
  <form method="post" action="/login">
   <label class="fl" for="pw">Senha de dono</label>
   <input id="pw" type="password" name="password" required minlength="12" autofocus autocomplete="new-password" placeholder="mínimo 12 caracteres">
   <label class="fl" for="pw2">Confirmar senha</label>
   <input id="pw2" type="password" name="password2" required autocomplete="new-password" placeholder="repita a senha">
   <label class="check"><input type="checkbox" required><span>Entendo que esta senha concede acesso total e não é recuperável. Vou guardá-la em um gerenciador.</span></label>
   <button class="btn" type="submit">Criar conta e continuar `+ui.Icon("arrow", "18")+`</button>
  </form>
 </div>
 <p class="foot">Depois deste passo, o acesso será sempre por login.</p>
</div>`))

var loginTmpl = tmpl("login", ui.Doc("Entrar", `
<div class="stack" style="max-width:420px">
 <div style="display:flex;flex-direction:column;align-items:center;gap:14px;text-align:center">
  <div class="logo" style="width:52px;height:52px;border-radius:14px">`+ui.Icon("logo", "27")+`</div>
  <div><h1>Entrar</h1><p class="sub">Acesso do dono em <span class="mono">{{.Host}}</span></p></div>
 </div>
 <div class="card big">
  `+errBox+`
  <form method="post" action="/login">
   <label class="fl" for="pw">Senha</label>
   <input id="pw" type="password" name="password" required autofocus autocomplete="current-password" placeholder="sua senha de dono">
   <button class="btn" type="submit">Entrar</button>
  </form>
  <p class="foot" style="margin-top:18px">Esqueceu a senha? Por segurança, ela só pode ser redefinida no servidor, pela linha de comando.</p>
 </div>
</div>`))

// refresh keeps elements marked with data-s in step with /stats.
const refresh = `<script>
async function tick(){try{
 const r=await fetch('/stats');if(r.redirected){location.href='/login';return}
 if(!r.ok)throw new Error(r.status);const s=await r.json();
 document.querySelectorAll('[data-s]').forEach(e=>{e.textContent=s[e.dataset.s]});
 const st=document.getElementById('state');st.className='st '+s.StateCSS;
 document.getElementById('sync').hidden=!s.Syncing;
 document.getElementById('syncbar').style.width=s.SyncPct+'%';
}catch(e){const st=document.getElementById('state');st.className='st no';st.textContent='Sem resposta do serviço'}}
setInterval(tick,3000);
</script>`

const syncBox = `<div id="sync" {{if not .Syncing}}hidden{{end}}><div class="d">Baixando histórico: <span data-s="SyncPct">{{.SyncPct}}</span>% · <span data-s="Messages">{{.Messages}}</span> mensagens</div><div class="sync"><i id="syncbar" style="width:{{.SyncPct}}%"></i></div></div>`

var overviewTmpl = tmpl("overview", ui.Page("Visão geral", "/", `
<div class="head"><div><h1>Visão geral</h1><p class="sub">Estado do serviço e do conector</p></div></div>
<div class="grid">
 {{with .S}}<div class="card">
  <div class="bar"><span class="k">WhatsApp</span><span id="state" class="st {{.StateCSS}}" data-s="State">{{.State}}</span></div>
  <div class="big1" data-s="Phone">{{.Phone}}</div>
  <div class="d"><span data-s="Last">{{.Last}}</span> · <span data-s="Memory">{{.Memory}}</span></div>
  `+syncBox+`
  {{if not .Paired}}<div class="line"><a class="sm" href="/pair">Parear agora</a></div>{{end}}
 </div>{{end}}
 <div class="card">
  <div class="bar"><span class="k">Conector MCP</span><span class="st">Online</span></div>
  <div class="big2">{{.MCP}}</div>
  <div class="d" data-s="Access">{{.S.Access}}</div>
 </div>
</div>
<div class="card">
 <div class="k">Token do conector</div>
 <div class="d">Para clientes sem OAuth, no cabeçalho Authorization: Bearer. Dá acesso total e não expira. A claude.ai não precisa dele.</div>
 <div class="line">
  <code id="tok">{{or .Token "nenhum token ativo"}}</code>
  {{if .Token}}<button class="sm" type="button" id="reveal">Revelar</button>
  <form method="post" action="/connector/token/rotate" onsubmit="return confirm('Gerar outro token? O atual para de funcionar na hora.')"><button class="sm bad">Rotacionar</button></form>
  <form method="post" action="/connector/token/disable" onsubmit="return confirm('Desativar o token? Quem o usa perde o acesso.')"><button class="sm bad">Desativar</button></form>
  {{else}}<form method="post" action="/connector/token/rotate"><button class="sm">Gerar token</button></form>{{end}}
 </div>
</div>
<div class="card rows">
 <div class="row"><div><b>Conjunto de ferramentas</b><div class="d">minimal lê, busca e envia; full libera as {{.Tools}}, incluindo grupos</div></div>
  <form class="seg" method="post" action="/settings/toolset">
   <button name="toolset" value="minimal" aria-pressed="{{.Minimal}}">minimal</button>
   <button name="toolset" value="full" aria-pressed="{{not .Minimal}}">full</button>
  </form></div>
 <div class="row"><div><b>Busca no histórico (FTS5)</b><div class="d"><span data-s="Messages">{{.S.Messages}}</span> mensagens indexadas em <span data-s="Chats">{{.S.Chats}}</span> conversas</div></div><span class="tag">Ativa</span></div>
 <div class="row"><div><b>Transcrição de áudios</b><div class="d">{{if .Transcriber}}torna os áudios buscáveis; “com Google” melhora o texto, mas envia todos os áudios a ele<br>{{.Google}} pelo Google · {{.Whisper}} pelo Whisper · {{.Waiting}} na fila{{else}}serviço de transcrição não configurado{{end}}</div></div>
  {{if .Transcriber}}<form class="seg" method="post" action="/settings/transcription">
   <button name="mode" value="off" aria-pressed="{{eq .Mode "off"}}">desligada</button>
   <button name="mode" value="local" aria-pressed="{{eq .Mode "local"}}">só local</button>
   <button name="mode" value="google" aria-pressed="{{eq .Mode "google"}}">com Google</button>
  </form>{{else}}<span class="tag off">Indisponível</span>{{end}}</div>
</div>
<script>
const rv=document.getElementById('reveal'),tk=document.getElementById('tok');
if(rv){const masked=tk.textContent;rv.onclick=async()=>{
 if(tk.classList.contains('open')){tk.textContent=masked;tk.classList.remove('open');rv.textContent='Revelar';return}
 try{const r=await fetch('/connector/token/reveal',{method:'POST'});if(!r.ok)throw 0;
 tk.textContent=(await r.json()).token;tk.classList.add('open');rv.textContent='Ocultar'}catch(e){rv.textContent='Falhou, tente de novo'}}}
</script>`+refresh))

var pairTmpl = tmpl("pair", ui.Doc("Pareamento", `
<div class="duo">
 <div class="l">
  <span class="chip">Pareamento</span>
  <h1 style="margin:16px 0 8px;font-size:26px">Conecte seu WhatsApp</h1>
  <p class="sub" style="margin:0 0 26px;font-size:14px">Escaneie o código com o celular onde o WhatsApp está instalado.</p>
  <ol class="steps">
   <li><span class="n">1</span><span>Abra o <b>WhatsApp</b> no celular</span></li>
   <li><span class="n">2</span><span>Toque em <b>Aparelhos conectados</b></span></li>
   <li><span class="n">3</span><span>Toque em <b>Conectar um aparelho</b></span></li>
   <li><span class="n">4</span><span>Aponte a câmera para o código</span></li>
  </ol>
  <div class="wait" role="status"><span class="dot warn" id="dot"></span><span id="msg">Aguardando leitura… o código renova sozinho.</span></div>
 </div>
 <div class="r">
  <div class="qr"><img id="qr" src="/pair.png" alt="Código QR para parear o WhatsApp"></div>
  <a href="/backup">Restaurar um backup</a>
  <a href="/">Voltar ao painel</a>
 </div>
</div>
<script>
const msg=document.getElementById('msg'),qr=document.getElementById('qr');
qr.onerror=()=>{msg.textContent='Gerando um novo código…'};
qr.onload=()=>{msg.textContent='Aguardando leitura… o código renova sozinho.'};
setInterval(async()=>{try{
 const r=await fetch('/stats');if(r.redirected){location.href='/login';return}
 const s=await r.json();
 if(s.Paired){document.getElementById('dot').className='dot';msg.textContent='Pareado! Abrindo o painel…';location.href='/';return}
 qr.src='/pair.png?'+Date.now();
}catch(e){msg.textContent='Sem resposta do serviço. Tentando de novo…'}},4000);
</script>`))

var pairedTmpl = tmpl("paired", ui.Page("Pareamento", "/pair", `
<div class="head"><div><h1>Pareamento</h1><p class="sub">Aparelho vinculado ao serviço</p></div></div>
<div class="card">
 <div class="bar"><span class="k">WhatsApp</span><span id="state" class="st {{.StateCSS}}" data-s="State">{{.State}}</span></div>
 <div class="big1" data-s="Phone">{{.Phone}}</div>
 <div class="d"><span data-s="Last">{{.Last}}</span> · <span data-s="Messages">{{.Messages}}</span> mensagens em <span data-s="Chats">{{.Chats}}</span> conversas</div>
 `+syncBox+`
</div>
<div class="card">
 <b style="font-size:14px">Parear de novo</b>
 <div class="d">Desvincula este aparelho e mostra um novo QR. As mensagens salvas são mantidas, e o WhatsApp reenvia o histórico recente.</div>
 <div class="line"><form method="post" action="/repair" onsubmit="return confirm('Desvincular e parear de novo? As mensagens salvas são mantidas.')"><button class="sm bad">Desvincular e parear de novo</button></form></div>
</div>`+refresh))

var connectorTmpl = tmpl("connector", ui.Page("Conector e OAuth", "/connector", `
<div class="head"><div><h1>Conector &amp; OAuth</h1><p class="sub">Como ligar a claude.ai e quem tem acesso</p></div></div>
<div class="card">
 <div class="k">Endereço do conector</div>
 <div class="line"><code id="url">{{.URL}}</code><button class="sm" type="button" id="copy">Copiar</button></div>
 {{if not .Public}}<div class="note" style="margin-top:14px">Este endereço só funciona na rede local. A claude.ai precisa de um endereço HTTPS público.</div>{{end}}
 <ol class="steps" style="margin-top:22px">
  <li><span class="n">1</span><span>Na claude.ai, abra <b>Configurações → Conectores</b></span></li>
  <li><span class="n">2</span><span>Adicione um <b>conector personalizado</b> e cole o endereço acima</span></li>
  <li><span class="n">3</span><span>Entre com a senha de dono e aprove as permissões</span></li>
 </ol>
</div>
<div class="card rows">
 <div class="row"><b>Clientes autorizados</b><span class="tag{{if not .Clients}} off{{end}}">{{len .Clients}}</span></div>
 {{range .Clients}}<div class="row"><div><b>{{.Name}}</b><div class="d">{{.Host}} · {{.Permissions}}<br>Último acesso renovado {{.Seen}}</div></div>
  <form method="post" action="/connector/revoke" onsubmit="return confirm('Revogar o acesso deste cliente?')"><input type="hidden" name="client_id" value="{{.ID}}"><button class="sm bad">Revogar</button></form></div>
 {{else}}<div class="row"><div class="d">Nenhum cliente autorizado ainda. Ele aparece aqui depois que você aprovar o acesso.</div></div>{{end}}
</div>
<div class="card rows">
 <div class="row"><div><b>Conversas bloqueadas para a IA</b><div class="d">Nenhum cliente lê, encontra ou responde estas conversas. Para bloquear, abra a conversa em <a class="lk" href="/messages">Mensagens</a>.</div></div><span class="tag{{if not .Blocked}} off{{end}}">{{len .Blocked}}</span></div>
 {{range .Blocked}}<div class="row"><b>{{.Name}}</b>
  <form method="post" action="/messages/block"><input type="hidden" name="chat" value="{{.JID}}"><input type="hidden" name="back" value="connector"><button class="sm" name="block" value="0" aria-label="Liberar {{.Name}}">Liberar</button></form></div>{{end}}
</div>
<script>
document.getElementById('copy').onclick=async e=>{const u=document.getElementById('url');
 try{await navigator.clipboard.writeText(u.textContent);e.target.textContent='Copiado'}
 catch(_){getSelection().selectAllChildren(u);e.target.textContent='Selecionado: use ⌘C'}}
</script>`))

var rowBody = `<div class="av c{{.Color}}" aria-hidden="true">{{.Initial}}</div>
   <div class="t"><div class="n"><span>{{if .Favorite}}<span class="fav" title="Favorita" role="img" aria-label="Favorita">★</span> {{end}}{{if .Blocked}}<span class="lock" title="Bloqueada para a IA" role="img" aria-label="Bloqueada para a IA">` + ui.Icon("lock", "12") + `</span> {{end}}{{.Name}}</span><time>{{.When}}</time></div><div class="p">{{.Preview}}</div></div>`

var messagesTmpl = tmpl("messages", ui.Page("Mensagens", "/messages", `
<div class="head"><h1>Mensagens</h1></div>
<div class="chat{{if .Cur}} sel{{end}}">
 <div class="list">
  <form action="/messages" role="search"><input type="search" name="q" value="{{.Q}}" aria-label="Buscar por nome ou mensagem" placeholder="Buscar nome ou em {{.Total}} mensagens…">{{if .Fav}}<input type="hidden" name="fav" value="1">{{end}}</form>
  <div class="tabs"><a href="/messages?q={{.Q}}"{{if not .Fav}} aria-current="true"{{end}}>Todas</a><a href="/messages?fav=1&amp;q={{.Q}}"{{if .Fav}} aria-current="true"{{end}}>Favoritas</a></div>
  <div class="items">
  {{if and .Q .Rows}}<div class="sec">Conversas</div>{{end}}
  {{range .Rows}}<a class="it{{if .Active}} on{{end}}"{{if .Active}} aria-current="true"{{end}} href="/messages?chat={{.JID}}&amp;q={{$.Q}}{{if $.Fav}}&amp;fav=1{{end}}">`+rowBody+`</a>{{end}}
  {{if .Hits}}<div class="sec">Mensagens</div>{{end}}
  {{range .Hits}}<a class="it{{if .Active}} on{{end}}"{{if .Active}} aria-current="true"{{end}} href="/messages?chat={{.JID}}&amp;q={{$.Q}}&amp;at={{.At}}&amp;m={{.MsgID}}">`+rowBody+`</a>{{end}}
  {{if not (or .Rows .Hits)}}<div class="empty">{{if .Q}}Nada encontrado para “{{.Q}}”.{{else if .Fav}}Nenhuma conversa favorita no WhatsApp.{{else}}Nenhuma conversa ainda.{{end}}</div>{{end}}
  </div>
 </div>
 <div class="conv">
 {{if .Cur}}
  <div class="h"><span>{{.Name}}</span><form method="post" action="/messages/block"><input type="hidden" name="chat" value="{{.Cur}}">{{if .Blocked}}<button name="block" value="0" title="A IA não lê nem responde esta conversa">`+ui.Icon("lock", "13")+`Liberar para a IA</button>{{else}}<button name="block" value="1" title="A IA deixa de ler e responder esta conversa">Bloquear para a IA</button>{{end}}</form><a href="/messages?q={{.Q}}{{if .Fav}}&amp;fav=1{{end}}">Fechar</a></div>
  <div class="msgs" id="msgs" tabindex="0" aria-label="Conversa">
  {{if .Older}}<a class="older" href="/messages?chat={{.Cur}}&amp;q={{.Q}}&amp;at={{.Older}}{{if .Fav}}&amp;fav=1{{end}}">Ver mensagens anteriores</a>{{end}}
  {{range .Msgs}}{{if .Day}}<div class="day">{{.Day}}</div>{{end}}<div class="m{{if .Mine}} me{{end}}{{if .Hit}} hit{{end}}">{{if .Who}}<span class="f">{{.Who}}</span>{{end}}{{if .Quote}}<span class="q">{{if .QuoteWho}}<b>{{.QuoteWho}}</b>{{end}}{{.Quote}}</span>{{end}}{{$src := printf "/media?chat=%s&m=%s" (urlquery $.Cur) (urlquery .ID)}}{{if or (eq .Media "foto") (eq .Media "figurinha")}}<a class="pic" href="{{$src}}" target="_blank"><img loading="lazy" src="{{$src}}" alt="{{.Media}}" onerror="this.replaceWith('['+this.alt+' indisponível]')"></a>{{else if eq .Media "áudio"}}<div class="au" data-bars="{{.Bars}}"><button type="button" class="pl" aria-label="Reproduzir"></button><input type="range" min="0" max="{{or .Seconds 1}}" step="0.1" value="0" aria-label="Posição no áudio"><span class="t">{{.Length}}</span><button type="button" class="sp" aria-label="Velocidade">1×</button><audio preload="none" src="{{$src}}"></audio></div>{{end}}{{.Text}}{{if or (eq .Media "documento") (eq .Media "vídeo")}} <a class="open" href="{{$src}}" target="_blank">Abrir</a>{{end}}<time>{{if .Deleted}}apagada · {{end}}{{if .By}}transcrito por {{.By}} · {{end}}{{.Time}}</time></div>
  {{else}}<div class="empty">Nenhuma mensagem salva desta conversa. As novas aparecem aqui conforme chegarem.</div>{{end}}
  {{if .Newer}}<a class="older" href="/messages?chat={{.Cur}}&amp;q={{.Q}}&amp;at={{.Newer}}{{if .Fav}}&amp;fav=1{{end}}">Ver mensagens mais recentes</a>{{end}}
  </div>
  <script>
  const box=document.getElementById('msgs'),hit=box.querySelector('.hit');
  if(hit)hit.scrollIntoView({block:'center'});else if(!{{if .Newer}}true{{else}}false{{end}})box.scrollTop=box.scrollHeight;
  const clock=s=>Math.floor(s/60)+':'+String(Math.floor(s%60)).padStart(2,'0');
  box.querySelectorAll('.au').forEach(el=>{
   const a=el.querySelector('audio'),pos=el.querySelector('input'),pl=el.querySelector('.pl'),sp=el.querySelector('.sp'),t=el.querySelector('.t'),full=t.textContent;
   const bars=el.dataset.bars?el.dataset.bars.split(',').map(Number):[];
   if(bars.length){
    const top=Math.max(...bars,1),svg='<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 '+bars.length*3+' 28" preserveAspectRatio="none">'+
     bars.map((v,i)=>{const h=Math.max(3,v/top*28);return '<rect x="'+(i*3+.5)+'" y="'+(28-h)/2+'" width="2" height="'+h+'" rx="1"/>'}).join('')+'</svg>';
    pos.style.webkitMaskImage=pos.style.maskImage='url("data:image/svg+xml,'+encodeURIComponent(svg)+'")';
   }else pos.classList.add('flat');
   const show=()=>{pos.style.setProperty('--p',pos.value/pos.max*100+'%');t.textContent=+pos.value?clock(+pos.value):full;pos.setAttribute('aria-valuetext',clock(+pos.value))};
   pl.onclick=()=>{if(a.paused)a.play().catch(()=>{});else a.pause()};
   sp.onclick=()=>{a.defaultPlaybackRate=a.playbackRate={1:1.5,1.5:2,2:1}[a.playbackRate]||1;sp.textContent=String(a.playbackRate).replace('.',',')+'×'};
   pos.oninput=()=>{a.currentTime=+pos.value;show()};
   a.onplay=()=>{box.querySelectorAll('audio').forEach(o=>{if(o!==a)o.pause()});pl.classList.add('on');pl.setAttribute('aria-label','Pausar')};
   a.onpause=()=>{pl.classList.remove('on');pl.setAttribute('aria-label','Reproduzir')};
   a.ontimeupdate=()=>{pos.value=a.currentTime;show()};
   a.onended=()=>{pos.value=0;show()};
   a.onerror=()=>{el.replaceWith('[áudio indisponível] ')};
  });
  document.querySelector('.it.on')?.scrollIntoView({block:'nearest'});
  </script>
 {{else}}<div class="empty">Escolha uma conversa ou busque por uma palavra.</div>{{end}}
 </div>
</div>`))

var scheduledTmpl = tmpl("scheduled", ui.Page("Agendadas", "/scheduled", `
<div class="head"><div><h1>Agendadas</h1><p class="sub">Mensagens que o serviço envia sozinho no horário marcado</p></div></div>
<div class="card rows">
 <div class="row"><b>Vão sair</b><span class="tag{{if not .Pending}} off{{end}}">{{len .Pending}}</span></div>
 {{range .Pending}}<div class="row"><div><b>{{.Name}}</b><div class="d">{{.When}}</div><div class="tx">{{.Text}}</div></div>
  <form method="post" action="/scheduled/cancel" onsubmit="return confirm('Cancelar esta mensagem? Ela não será enviada.')"><input type="hidden" name="id" value="{{.ID}}"><button class="sm bad" aria-label="Cancelar a mensagem para {{.Name}}, {{.When}}">Cancelar</button></form></div>
 {{else}}<div class="row"><div class="d">Nada agendado. Peça à IA, por exemplo: “manda parabéns para a Ana amanhã às 9h”.</div></div>{{end}}
</div>
{{if .Done}}<div class="card rows">
 <div class="row"><b>Últimos 30 dias</b></div>
 {{range .Done}}<div class="row"><div><b>{{.Name}}</b><div class="d">{{.When}}{{if .Error}} · {{.Error}}{{end}}</div><div class="tx">{{.Text}}</div></div><span class="tag{{if .Failed}} bad{{else if ne .State "Enviada"}} off{{end}}">{{.State}}</span></div>{{end}}
</div>{{end}}
<p class="sub">Se o serviço estiver desligado no horário, a mensagem ainda sai com até 1 hora de atraso. Depois disso, não é enviada.</p>`))

var backupTmpl = tmpl("backup", ui.Page("Backup", "/backup", `
<div class="head"><div><h1>Backup</h1><p class="sub">Guarde e recupere suas mensagens</p></div></div>
<div class="note" id="job" role="status" hidden></div>
<div class="card rows">
 <div class="row"><div><b>Baixar backup</b><div class="d">Mensagens, fotos, áudios e documentos em um arquivo protegido por senha. Guarde-o fora deste computador.<br>{{if .Last}}Último download {{.Last}}{{else}}Nenhum backup baixado ainda{{end}}</div></div>
  <button class="sm" type="button" data-open="dl">Baixar</button></div>
 <div class="row"><div><b>Restaurar de um arquivo</b><div class="d">Acrescenta o que estiver faltando. Nada do que já está aqui é apagado.</div></div>
  <button class="sm" type="button" data-open="rs">Restaurar</button></div>
</div>
{{if .Remind}}<div class="note">{{if .Last}}Seu último backup baixado tem mais de 30 dias.{{else}}Você ainda não baixou um backup.{{end}} As cópias automáticas ficam neste mesmo servidor: se ele se perder, elas se perdem junto.</div>{{end}}
<div class="card rows">
 <div class="row"><div><b>Cópias automáticas</b><div class="d">Uma por dia, guardando as últimas 7. Só as mensagens, sem fotos e outros arquivos.</div></div>
  <form class="seg" method="post" action="/settings/backup">
   <button name="auto" value="on" aria-pressed="{{.Auto}}">ligadas</button>
   <button name="auto" value="off" aria-pressed="{{not .Auto}}">desligadas</button>
  </form></div>
 {{if .AutoError}}<div class="row"><div class="err" role="alert" style="margin:0">A última cópia falhou: {{.AutoError}}</div></div>{{end}}
 {{range .Copies}}<div class="row"><div><b>{{.When}}</b><div class="d">{{.Size}}</div></div>
  <div class="acts"><button class="sm" type="button" data-open="dl" data-copy="{{.ID}}" data-when="{{.When}}" aria-label="Baixar a cópia de {{.When}}">Baixar</button>
  <button class="sm" type="button" data-open="rs" data-copy="{{.ID}}" data-when="{{.When}}" aria-label="Restaurar a cópia de {{.When}}">Restaurar</button></div></div>
 {{else}}<div class="row"><div class="d">Nenhuma cópia ainda.{{if .Auto}} A primeira é feita até uma hora depois de chegarem mensagens.{{end}}</div></div>{{end}}
</div>
<p class="sub">O backup não leva a conexão com o WhatsApp, a senha do painel nem os acessos da IA. Em uma instalação nova, crie a senha, restaure o arquivo e pareie de novo.</p>

<dialog id="dl" aria-labelledby="dlt"><form method="post" action="/backup/download">
 <h2 id="dlt">Baixar backup</h2><p class="sub" data-when></p>
 <input type="hidden" name="copy">
 <label class="fl" for="p1">Crie uma senha para o arquivo</label>
 <input id="p1" type="password" name="password" required minlength="{{.Min}}" autocomplete="new-password" placeholder="mínimo {{.Min}} caracteres">
 <label class="fl" for="p2">Repita a senha</label>
 <input id="p2" type="password" name="password2" required autocomplete="new-password">
 <p class="sub">Sem esta senha, o arquivo não abre. Ela não pode ser recuperada.</p>
 <div class="line"><button class="sm" type="button" data-close>Cancelar</button><button class="sm go">Baixar</button></div>
</form></dialog>

<dialog id="rs" aria-labelledby="rst"><form method="post" action="/backup/restore">
 <h2 id="rst">Restaurar backup</h2><p class="sub" data-when></p>
 <input type="hidden" name="copy">
 <div data-file><label class="fl" for="f">Arquivo de backup</label>
 <input id="f" type="file" accept=".age" required>
 <label class="fl" for="p3">Senha do arquivo</label>
 <input id="p3" type="password" name="password" required autocomplete="off"></div>
 <label class="fl" for="p4">Senha do painel</label>
 <input id="p4" type="password" name="owner" required autocomplete="current-password">
 <div class="err" role="alert" hidden></div>
 <div class="line"><button class="sm" type="button" data-close>Cancelar</button><button class="sm go">Restaurar</button></div>
</form></dialog>
<script>
const $=id=>document.getElementById(id),job=$('job'),dl=$('dl'),rs=$('rs'),part={{.Part}};
const say=t=>{job.hidden=false;job.textContent=t};
document.querySelectorAll('[data-open]').forEach(b=>{b.onclick=()=>{
 const d=$(b.dataset.open),copy=b.dataset.copy||'';
 d.querySelector('form').reset();d.querySelector('[name=copy]').value=copy;
 d.querySelector('p[data-when]').textContent=copy?'Cópia de '+b.dataset.when+', só as mensagens':'';
 const file=d.querySelector('[data-file]');
 if(file){file.hidden=!!copy;file.querySelectorAll('input').forEach(i=>{i.disabled=!!copy});d.querySelector('.err').hidden=true}
 d.showModal()}});
document.querySelectorAll('[data-close]').forEach(b=>{b.onclick=()=>b.closest('dialog').close()});
const same=()=>$('p2').setCustomValidity($('p1').value===$('p2').value?'':'As senhas não são iguais.');
$('p1').oninput=$('p2').oninput=same;
dl.querySelector('form').onsubmit=()=>{setTimeout(()=>dl.close());say('Preparando o arquivo. O download começa em instantes.')};
let sent; // stays on the server when only the password was wrong
async function ask(url,opt){const r=await fetch(url,opt);if(r.redirected){location.href='/login';throw new Error('sessão encerrada')}
 if(!r.ok)throw new Error((await r.text()).trim()||'erro '+r.status);return r}
async function watch(started){for(;;){
 const s=await(await ask('/backup/job')).json();
 if(!s.Running){if(s.Text)say(s.Text);if(started&&!s.Failed)sent=null;return}
 say('Restaurando. Pode levar alguns minutos; não desligue o serviço.');
 await new Promise(r=>setTimeout(r,1000))}}
rs.querySelector('form').onsubmit=async e=>{e.preventDefault();
 const fm=e.target,go=fm.querySelector('.go'),err=fm.querySelector('.err'),data=new URLSearchParams(new FormData(fm)),file=$('f').files[0],key=file&&[file.name,file.size,file.lastModified].join();
 err.hidden=true;go.disabled=true;
 try{
  if(!data.get('copy')&&sent!==key){
   for(let at=0;at<file.size;at+=part){go.textContent='Enviando '+Math.floor(at/file.size*100)+'%';
    await ask('/backup/upload?offset='+at,{method:'POST',body:file.slice(at,at+part)})}
   sent=key}
  await ask('/backup/restore',{method:'POST',body:data});
  rs.close();await watch(true);
 }catch(x){if(rs.open){err.hidden=false;err.textContent=x.message}else say('Sem resposta do serviço. Recarregue a página para ver o resultado.')}
 finally{go.disabled=false;go.textContent='Restaurar'}};
watch().catch(()=>{});
</script>`))
