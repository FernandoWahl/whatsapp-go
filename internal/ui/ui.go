// Package ui holds the shared look (palette, typography, components) for the
// owner web pages and the OAuth consent screen, so both read as one design.
package ui

import (
	"strings"

	"github.com/FernandoWahl/whatsapp-go/internal/version"
)

const fonts = `<link rel="preconnect" href="https://fonts.googleapis.com">` +
	`<link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>` +
	`<link href="https://fonts.googleapis.com/css2?family=Inter:wght@400;500;600;700&family=JetBrains+Mono:wght@500;700&display=swap" rel="stylesheet">`

const css = `
:root{color-scheme:light dark;--ground:light-dark(#F2F4F3,#0F1513);--card:light-dark(#fff,#17201D);--soft:light-dark(#F7FAF8,#121A17);--ink:light-dark(#11211C,#E6ECE9);--ink2:light-dark(#3C4A45,#BCC7C2);--muted:light-dark(#5B6B65,#9AA8A2);--line:light-dark(#E4E9E7,#2A3531);--line2:light-dark(#EEF2F0,#232E2A);--field:light-dark(#D7DEDB,#3A4843);--chipbg:light-dark(#EAEFEC,#26312D);--accent:#0E9F6E;--accentd:#0B8457;--green:light-dark(#066F4B,#4CC796);--warn:#E0A52E;--danger:light-dark(#C0372B,#F08A7E);--dark:light-dark(#0E1613,#0A0F0D);--mono:'JetBrains Mono',ui-monospace,monospace}
[data-theme=light]{color-scheme:light}
[data-theme=dark]{color-scheme:dark}
*{box-sizing:border-box}
body{margin:0;background:var(--ground);color:var(--ink);font-family:Inter,system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
a{color:inherit;text-decoration:none}
h1{margin:0;font-size:24px;letter-spacing:-.02em}
form{margin:0}
svg{flex:none}
.mono{font-family:var(--mono)}
:focus-visible{outline:2px solid var(--accent);outline-offset:2px}
.center{min-height:100vh;display:flex;align-items:center;justify-content:center;padding:48px 24px}
.stack{width:100%;display:flex;flex-direction:column;gap:22px}
.card{background:var(--card);border:1px solid var(--line);border-radius:16px;padding:22px}
.card.big{border-radius:18px;padding:32px;box-shadow:0 1px 2px rgba(17,33,28,.04)}
.logo{width:36px;height:36px;border-radius:10px;background:var(--accent);color:#fff;display:flex;align-items:center;justify-content:center;flex:none}
.sub{margin:5px 0 0;font-size:13.5px;line-height:1.5;color:var(--muted)}
.chip{display:inline-block;font-size:11px;font-weight:600;letter-spacing:.08em;text-transform:uppercase;color:var(--green);background:rgba(14,159,110,.1);padding:4px 10px;border-radius:999px}
.foot{margin:0;text-align:center;font-size:12.5px;line-height:1.5;color:var(--muted)}
.foot a{color:var(--green);font-weight:600;border-bottom:1px solid rgba(6,111,75,.3)}
.fl{display:block;font-size:13px;font-weight:600;margin:18px 0 7px}
.fl:first-child{margin-top:0}
input[type=password],input[type=search],input[type=file]{width:100%;height:46px;padding:0 14px;font-size:14px;font-family:inherit;color:var(--ink);border:1px solid var(--field);border-radius:11px;background:light-dark(#FBFCFC,#121A17)}
input[type=file]{padding:12px 14px;font-size:13px}
dialog{width:calc(100% - 32px);max-width:440px;padding:26px;border:1px solid var(--line);border-radius:18px;background:var(--card);color:var(--ink)}
dialog::backdrop{background:rgba(10,15,13,.55)}
dialog h2{margin:0 0 18px;font-size:19px}dialog h2+.sub{margin:-12px 0 18px}dialog h2+.sub:empty{display:none}
dialog .err{margin:18px 0 0}
dialog .line{justify-content:flex-end;margin-top:22px}
.acts{display:flex;gap:8px}
.check{display:flex;gap:10px;align-items:flex-start;margin:18px 0 0;font-size:13px;line-height:1.5;color:var(--ink2);cursor:pointer}
.check input{margin-top:2px;width:16px;height:16px;flex:none;accent-color:var(--accent)}
.btn{display:flex;align-items:center;justify-content:center;gap:8px;width:100%;height:48px;margin-top:22px;font-size:15px;font-weight:600;font-family:inherit;border:0;border-radius:12px;background:var(--accent);color:#fff;cursor:pointer}
.btn:hover{background:var(--accentd)}
.btn.ghost{background:var(--card);color:var(--ink2);border:1px solid var(--field)}
.btn.ghost:hover,.sm:hover{background:var(--ground)}
.pair{display:flex;gap:12px}.pair .btn{margin:0}
.sm{height:44px;padding:0 16px;font-size:13.5px;font-weight:600;font-family:inherit;color:var(--ink);background:var(--card);border:1px solid var(--field);border-radius:10px;cursor:pointer;display:inline-flex;align-items:center}
.sm.go{background:var(--accentd);border-color:var(--accentd);color:#fff}
.sm:disabled{opacity:.7;cursor:default}
.sm.bad{color:var(--danger);border-color:light-dark(#EDD3CF,#5A302B)}
.warn{background:light-dark(#FDF3DF,#3A2E14);color:light-dark(#7A4B00,#F0CB80);font-size:13px;line-height:1.45;padding:11px 13px;border-radius:10px;margin:0 0 18px;overflow-wrap:anywhere}
.err{background:light-dark(#FCEDEB,#3B1D1A);color:var(--danger);font-size:13px;font-weight:500;padding:11px 13px;border-radius:10px;margin:0 0 18px}
.note{background:rgba(224,165,46,.14);color:light-dark(#6E4710,#E8C583);font-size:13px;line-height:1.5;padding:12px 14px;border-radius:11px}
.shell{min-height:100vh;display:flex}
.side{width:252px;flex:none;background:var(--dark);color:#D6DEDA;padding:24px 18px;display:flex;flex-direction:column;gap:6px;position:sticky;top:0;height:100vh}
.side .top{display:flex;align-items:center;gap:11px;padding:4px 8px 20px;font-weight:700;font-size:15px;color:#fff}
.side a{display:flex;align-items:center;gap:11px;padding:11px 12px;border-radius:10px;color:#AEB9B4;font-size:14px;white-space:nowrap}
.side a:hover{color:#fff}
.side button{width:40px;height:40px;flex:none;display:grid;place-items:center;padding:0;border:0;border-radius:10px;background:none;color:#AEB9B4;cursor:pointer}
.side button:hover{color:#fff;background:rgba(255,255,255,.08)}
.side a.on{background:rgba(255,255,255,.08);color:#fff;font-weight:600}
.side .ver{margin-top:2px;font-size:11.5px;font-weight:500;color:#8A9690}
.side .out{margin-top:auto;border-top:1px solid rgba(255,255,255,.08);padding-top:12px;display:flex;align-items:center;gap:6px}
.side .out a{flex:1}
.main{flex:1;min-width:0;padding:34px 40px;display:flex;flex-direction:column;gap:22px}
.head{display:flex;align-items:center;justify-content:space-between;flex-wrap:wrap;gap:12px}
.grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:18px}
.k{font-size:13px;font-weight:600;color:var(--muted)}
.bar{display:flex;align-items:center;justify-content:space-between;gap:12px}
.st{display:flex;align-items:center;gap:6px;font-size:12px;font-weight:600;color:var(--green)}
.st::before,.dot{content:"";width:8px;height:8px;border-radius:50%;background:var(--accent);flex:none}
.st.warn{color:light-dark(#8A5A1A,#E3B663)}.st.warn::before,.dot.warn{background:var(--warn)}
.st.no{color:var(--danger)}.st.no::before{background:var(--danger)}
.big1{margin-top:14px;font-size:20px;font-weight:700;font-family:var(--mono)}
.big2{margin-top:14px;font-size:14px;font-weight:600;font-family:var(--mono);overflow-wrap:anywhere}
.d{margin-top:6px;font-size:12.5px;line-height:1.5;color:var(--muted)}
.line{display:flex;align-items:center;gap:12px;flex-wrap:wrap;margin-top:12px}
.line code{flex:1 1 280px;min-width:0;font-family:var(--mono);font-size:14px;background:var(--ground);border:1px solid var(--line);border-radius:10px;padding:12px 14px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.line code.open{white-space:normal;overflow-wrap:anywhere}
.rows{padding:8px 22px}
.row{display:flex;align-items:center;justify-content:space-between;gap:16px;padding:16px 0;border-bottom:1px solid var(--line2)}
.row:last-child{border-bottom:0}
.row b{display:block;font-size:14px;font-weight:600}
.row .d{margin-top:3px}
.seg{display:inline-flex;background:var(--ground);border:1px solid var(--line);border-radius:10px;padding:3px}
.seg button{padding:7px 15px;font-size:13px;font-weight:500;font-family:inherit;color:var(--muted);background:none;border:0;border-radius:8px;cursor:pointer}
.seg button[aria-pressed=true]{font-weight:600;color:var(--ink);background:light-dark(#fff,#33403B);box-shadow:0 1px 1px rgba(0,0,0,.05)}
.tag{font-size:12px;font-weight:600;color:var(--green);background:rgba(14,159,110,.1);padding:5px 11px;border-radius:999px;white-space:nowrap}
.tag.bad{color:var(--danger);background:light-dark(#FCEDEB,#3B1D1A)}
.tag.off{color:var(--muted);background:var(--ground)}
.sync{height:6px;border-radius:99px;background:var(--line2);overflow:hidden;margin-top:12px}
.sync i{display:block;height:100%;background:var(--accent);transition:width .4s}
[hidden]{display:none!important}
.steps{list-style:none;margin:0;padding:0;display:flex;flex-direction:column;gap:18px}
.steps li{display:flex;gap:13px;font-size:14px;line-height:1.5}
.steps li>span:last-child{padding-top:2px}
.steps .n{flex:none;width:26px;height:26px;border-radius:50%;background:var(--accent);color:#fff;font-size:13px;font-weight:700;display:flex;align-items:center;justify-content:center}
.duo{width:100%;max-width:880px;background:var(--card);border:1px solid var(--line);border-radius:20px;box-shadow:0 1px 2px rgba(17,33,28,.04);overflow:hidden;display:flex;flex-wrap:wrap}
.duo>div{min-width:0;padding:38px 36px}
.duo .l{flex:1 1 400px}
.duo .r{flex:1 1 320px;background:var(--dark);display:flex;flex-direction:column;align-items:center;justify-content:center;gap:16px}
.duo .r a{font-size:13px;color:#AEB9B4;border-bottom:1px solid rgba(174,185,180,.4)}
.qr{background:#fff;border-radius:16px;padding:18px}
.qr img{display:block;width:208px;height:208px;image-rendering:pixelated}
.wait{display:flex;align-items:center;gap:9px;margin-top:28px;padding:12px 14px;background:var(--ground);border-radius:11px;font-size:13px;color:var(--ink2)}
.perm{border:1px solid var(--line2);border-radius:13px;padding:6px 16px;margin-bottom:22px}
.perm>div{display:flex;gap:12px;align-items:flex-start;padding:13px 0;border-bottom:1px solid var(--ground);color:var(--green)}
.perm>div:last-child{border-bottom:0}
.perm b{display:block;font-size:14px;font-weight:600;color:var(--ink)}
.perm .d{margin-top:2px}
.chat{display:flex;border:1px solid var(--line);border-radius:16px;overflow:hidden;background:var(--card);flex:none;height:calc(100vh - 132px);min-height:420px}
.list{flex:1 1 240px;max-width:360px;min-width:0;border-right:1px solid var(--line2);display:flex;flex-direction:column}
.list form{padding:10px 12px;border-bottom:1px solid var(--line2)}
.list form input{height:40px;font-size:13px}
.items{overflow-y:auto;flex:1}
.tabs{display:flex;gap:6px;padding:10px 12px;border-bottom:1px solid var(--line2)}
.tabs a{font-size:12.5px;font-weight:600;color:var(--muted);background:var(--ground);padding:6px 12px;border-radius:999px}
.tabs a[aria-current]{color:var(--green);background:rgba(14,159,110,.12)}
.fav{color:light-dark(#A8741A,#D9A441)}
.sec{padding:10px 16px 6px;font-size:11.5px;font-weight:600;color:var(--muted)}
.it{padding:14px 16px;display:flex;gap:12px;border-bottom:1px solid light-dark(#F4F7F5,#232E2A)}
.it.on,.it:hover{background:var(--soft)}
.av{width:40px;height:40px;border-radius:50%;background:light-dark(#D7E6DF,#263A32);color:var(--ink2);font-size:15px;font-weight:600;flex:none;display:flex;align-items:center;justify-content:center}
.av.c1{background:light-dark(#E6E0D7,#3A3428)}.av.c2{background:light-dark(#DDE2E0,#2E3734)}.av.c3{background:light-dark(#D9E2EC,#26343F)}
.it .t{min-width:0;flex:1}
.it .n{display:flex;justify-content:space-between;gap:8px;font-size:14px;font-weight:600}
.it .n span,.it .p{white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.it time{font-size:11px;font-weight:500;color:var(--muted);flex:none;padding-top:2px}
.it .p{font-size:12.5px;color:var(--muted);margin-top:2px}
.conv{flex:2 1 320px;min-width:0;display:flex;flex-direction:column;background:var(--soft)}
.conv .h{padding:14px 20px;background:var(--card);border-bottom:1px solid var(--line2);font-size:14px;font-weight:600;display:flex;gap:12px;align-items:center;justify-content:space-between}
.conv .h>span{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.conv .h a,.conv .h button{font-size:12.5px;color:var(--green)}
.conv .h button{display:flex;align-items:center;gap:5px;padding:4px 0;border:0;background:none;font-family:inherit;font-weight:600;cursor:pointer}
.lock{color:var(--muted)}.lock svg{vertical-align:-1px}
.lk{color:var(--green);font-weight:600}
.tx{margin-top:6px;font-size:13.5px;line-height:1.45;color:var(--ink2);white-space:pre-wrap;overflow-wrap:anywhere}
.msgs{flex:1;overflow-y:auto;padding:20px;display:flex;flex-direction:column;gap:12px}
.m{align-self:flex-start;max-width:70%;background:var(--card);border:1px solid var(--chipbg);border-radius:4px 14px 14px 14px;padding:10px 13px;font-size:13.5px;line-height:1.45;white-space:pre-wrap;overflow-wrap:anywhere}
.m.me{align-self:flex-end;--me:light-dark(#DCF3E7,#123829);background:var(--me);border-color:var(--me);border-radius:14px 4px 14px 14px}
.m.hit{outline:2px solid var(--accent)}
.m .f{display:block;font-size:12px;font-weight:600;color:var(--green);margin-bottom:2px}
.m .pic{display:block;min-height:20px}.m .pic img{display:block;width:240px;max-width:100%;height:200px;object-fit:cover;border-radius:8px;background:var(--chipbg);margin-bottom:4px}
.m .pic img[alt=figurinha]{width:120px;height:120px;object-fit:contain;background:none}
.au{display:flex;align-items:center;gap:10px;width:330px;max-width:100%;padding:2px 0 6px}
.au button{border:0;cursor:pointer;flex:none}
.au .pl{width:36px;height:36px;border-radius:50%;background:var(--accentd);display:grid;place-items:center}
.au .pl::before{content:'';width:12px;height:14px;margin-left:3px;background:#fff;clip-path:polygon(0 0,100% 50%,0 100%)}
.au .pl.on::before{margin-left:0;clip-path:polygon(0 0,35% 0,35% 100%,65% 100%,65% 0,100% 0,100% 100%,0 100%)}
.au input{-webkit-appearance:none;appearance:none;flex:1;min-width:0;height:28px;margin:0;border:0;padding:0;border-radius:0;cursor:pointer;background:linear-gradient(to right,var(--accentd) var(--p,0%),light-dark(#A9B8B1,#4F5F58) var(--p,0%));-webkit-mask-size:100% 100%;mask-size:100% 100%}
.au input.flat{height:4px;border-radius:2px}
.au input::-webkit-slider-thumb{-webkit-appearance:none;width:1px;height:28px;background:none}
.au input::-moz-range-thumb{width:1px;height:28px;border:0;background:none}
.au:has(input:focus-visible){outline:2px solid var(--accent);outline-offset:2px;border-radius:8px}
.au .t{font-size:12px;color:var(--muted);font-variant-numeric:tabular-nums;min-width:28px;text-align:right}
.au .sp{font:600 11px/1 inherit;font-family:inherit;color:var(--ink2);background:light-dark(rgba(17,33,28,.08),rgba(255,255,255,.1));border-radius:10px;padding:5px 0;width:34px}
.m .q{display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:3;overflow:hidden;margin:2px 0 6px;padding:5px 9px;border-left:3px solid var(--accent);border-radius:6px;background:light-dark(rgba(17,33,28,.05),rgba(255,255,255,.06));font-size:12.5px;color:var(--ink2)}
.m .q b{display:block;font-size:12px;color:var(--green)}
.m .link{color:var(--green);text-decoration:underline;text-underline-offset:2px}
.m .open{color:var(--green);font-weight:600}
.m time{display:block;font-size:11px;color:var(--muted);text-align:right;margin-top:3px}
.day{align-self:center;font-size:11.5px;color:var(--muted);background:var(--chipbg);padding:4px 11px;border-radius:999px}
.older{align-self:center;font-size:12.5px;font-weight:600;color:var(--green)}
.empty{margin:auto;padding:24px;text-align:center;font-size:13.5px;line-height:1.5;color:var(--muted)}
@media(max-width:820px){
.shell{flex-direction:column}
.side{width:100%;height:auto;flex-direction:row;overflow-x:auto;padding:10px 12px;z-index:2}
.side .top{padding:0 6px 0 0}.side .top>div:last-child{display:none}
.side .out{margin:0;border:0;padding:0}
.main{padding:22px 16px}
.grid{grid-template-columns:1fr}
.row{flex-wrap:wrap}
.list{max-width:none}
.chat.sel .list,.chat:not(.sel) .conv{display:none}
.m{max-width:86%}
}
@media(prefers-reduced-motion:reduce){*{transition:none!important}}
`

var icons = map[string]string{
	"logo":   `<path d="M21 11.5a8.38 8.38 0 0 1-8.5 8.5 8.5 8.5 0 0 1-3.8-.9L3 21l1.9-5.7A8.5 8.5 0 0 1 12.5 3 8.38 8.38 0 0 1 21 11.5z"/>`,
	"home":   `<rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/>`,
	"qr":     `<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><path d="M14 14h3v3M21 21v.01M17 21h.01M21 17h.01"/>`,
	"shield": `<path d="M12 2 4 5v6c0 5 3.4 8.5 8 10 4.6-1.5 8-5 8-10V5l-8-3z"/>`,
	"chat":   `<path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/>`,
	"clock":  `<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>`,
	"lock":   `<rect x="4" y="11" width="16" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/>`,
	"save":   `<path d="M12 3v12M7 10l5 5 5-5M4 21h16"/>`,
	"exit":   `<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4M16 17l5-5-5-5M21 12H9"/>`,
	"theme":  `<circle cx="12" cy="12" r="9"/><path d="M12 3a9 9 0 0 1 0 18z" fill="currentColor"/>`,
	"arrow":  `<path d="M5 12h14M13 6l6 6-6 6"/>`,
	"search": `<circle cx="11" cy="11" r="7"/><path d="M21 21l-4.3-4.3"/>`,
	"send":   `<path d="M22 2 11 13M22 2l-7 20-4-9-9-4z"/>`,
	"group":  `<path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M23 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75"/>`,
}

// Icon returns one of the design's stroke icons at the given pixel size.
func Icon(name, size string) string {
	return `<svg width="` + size + `" height="` + size + `" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">` + icons[name] + `</svg>`
}

// themeJS runs before the page is drawn, so the chosen theme does not flash.
// Going back to the system's own theme forgets the choice and follows it again.
const themeJS = `<script>
{const r=document.documentElement,k='theme';let t;
try{t=localStorage.getItem(k)}catch(e){}
if(t)r.dataset.theme=t;
window.toggleTheme=()=>{const sys=matchMedia('(prefers-color-scheme:dark)').matches?'dark':'light';
const t=(r.dataset.theme||sys)==='dark'?'light':'dark';
if(t===sys)delete r.dataset.theme;else r.dataset.theme=t;
try{t===sys?localStorage.removeItem(k):localStorage.setItem(k,t)}catch(e){}}}
</script>`

// AppIcon is the app logo as a standalone SVG file.
var AppIcon = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48"><rect width="48" height="48" rx="13" fill="#0E9F6E"/><g transform="translate(11 11) scale(1.083)" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` + icons["logo"] + `</g></svg>`

func shell(title, body string) string {
	return `<!doctype html><html lang="pt-BR"><head><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width,initial-scale=1"><link rel="icon" href="/icon.svg" type="image/svg+xml"><title>` + title + ` · WhatsApp MCP</title>` +
		themeJS + fonts + `<style>` + css + `</style></head><body>` + body + `</body></html>`
}

// Doc wraps a standalone page body (which may contain html/template actions),
// centered on the screen.
func Doc(title, body string) string {
	return shell(title, `<main class="center">`+body+`</main>`)
}

var nav = []struct{ href, icon, label string }{
	{"/", "home", "Visão geral"},
	{"/pair", "qr", "Pareamento"},
	{"/connector", "shield", "Conector &amp; OAuth"},
	{"/messages", "chat", "Mensagens"},
	{"/scheduled", "clock", "Agendadas"},
	{"/backup", "save", "Backup"},
}

// Page wraps a body in the owner layout: the sidebar, with the item whose href
// is active highlighted, and the content column.
func Page(title, active, body string) string {
	var s strings.Builder
	s.WriteString(`<div class="shell"><nav class="side" aria-label="Principal"><div class="top"><div class="logo">` +
		Icon("logo", "20") + `</div><div>WhatsApp MCP<div class="ver">v` + version.Version + `</div></div></div>`)
	for _, n := range nav {
		on := ""
		if n.href == active {
			on = ` class="on" aria-current="page"`
		}
		s.WriteString(`<a href="` + n.href + `"` + on + `>` + Icon(n.icon, "18") + n.label + `</a>`)
	}
	s.WriteString(`<div class="out"><a href="/logout">` + Icon("exit", "18") + `Sair</a><button type="button" onclick="toggleTheme()" title="Alternar tema" aria-label="Alternar tema">` + Icon("theme", "18") + `</button></div></nav><main class="main">` + body + `</main></div>`)
	return shell(title, s.String())
}
