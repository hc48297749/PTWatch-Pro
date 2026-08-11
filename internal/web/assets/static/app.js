const PTW_BASE=window.PTW_BASE||"",PTW_TZ=window.PTW_TZ||"Asia/Shanghai";
window.PTW={
  goBack(){
    try{const previous=new URL(document.referrer);if(previous.origin===location.origin&&history.length>1){history.back();return}}catch(_){}
    location.assign(PTW_BASE+"/");
  },
  toggleTheme(){
    const next=document.documentElement.dataset.theme==="dark"?"light":"dark";
    document.documentElement.dataset.theme=next;
    try{localStorage.setItem("ptw-theme",next)}catch(_){}
    document.querySelector('meta[name="theme-color"]')?.setAttribute("content",next==="dark"?"#08111f":"#f4f8fc");
    drawAll();
  }
};

function safeErrorSource(raw){try{const value=new URL(raw||"",location.href);return value.origin+value.pathname}catch(_){return String(raw||"").slice(0,500)}}
function reportClientError(payload){
  const body={kind:String(payload.kind||"error").slice(0,40),message:String(payload.message||"未知前端异常").slice(0,1000),source:safeErrorSource(payload.source),stack:String(payload.stack||"").slice(0,5000),page:location.pathname,line:Number(payload.line)||0,column:Number(payload.column)||0,user_agent:navigator.userAgent};
  fetch(PTW_BASE+"/api/client-log",{method:"POST",headers:{"Content-Type":"application/json"},credentials:"same-origin",keepalive:true,body:JSON.stringify(body)}).catch(()=>{});
}
window.addEventListener("error",event=>reportClientError({kind:"error",message:event.message||"资源加载失败",source:event.filename||event.target?.src||event.target?.href,line:event.lineno,column:event.colno,stack:event.error?.stack}),true);
window.addEventListener("unhandledrejection",event=>{const reason=event.reason;reportClientError({kind:"unhandledrejection",message:reason?.message||String(reason||"Promise rejected"),stack:reason?.stack||""})});

async function initPWA(){
  if(!("serviceWorker" in navigator))return;
  const hadController=Boolean(navigator.serviceWorker.controller);
  let reloading=false;
  navigator.serviceWorker.addEventListener("controllerchange",()=>{
    if(!hadController||reloading)return;
    reloading=true;
    try{const key="ptw-sw-reload-"+(window.PTW_VERSION||"");if(sessionStorage.getItem(key))return;sessionStorage.setItem(key,"1")}catch(_){}
    location.reload();
  });
  try{
    const workerURL=PTW_BASE+"/static/sw.js?v="+encodeURIComponent(window.PTW_VERSION||"dev");
    const registration=await navigator.serviceWorker.register(workerURL,{scope:PTW_BASE+"/",updateViaCache:"none"});
    if(registration.waiting)registration.waiting.postMessage({type:"SKIP_WAITING"});
    registration.addEventListener("updatefound",()=>{const worker=registration.installing;worker?.addEventListener("statechange",()=>{if(worker.state==="installed"&&registration.waiting)registration.waiting.postMessage({type:"SKIP_WAITING"})})});
    registration.update().catch(()=>{});
  }catch(error){reportClientError({kind:"service-worker",message:error.message||String(error),stack:error.stack||""})}
}
document.addEventListener("submit",e=>{const f=e.target.closest("form[data-busy]");if(!f)return;const box=document.getElementById("busy"),txt=document.getElementById("busy-text");if(box){box.hidden=false;txt.textContent=f.dataset.busy||"正在处理…";}});
function formatBytes(v){if(!isFinite(v)||v<=0)return"0 B";const u=["B","KiB","MiB","GiB","TiB","PiB"];let i=0,n=v;while(n>=1024&&i<u.length-1){n/=1024;i++}return(i? n.toFixed(1):Math.round(n))+" "+u[i]}
function fmt(v,kind){if(v===null||v===undefined||!isFinite(Number(v)))return"—";if(kind==="bytes")return formatBytes(v);if(kind==="ratio")return Number(v).toFixed(3);return Number(v).toLocaleString("zh-CN",{maximumFractionDigits:2})}
function drawChart(canvas){let pts=[];try{pts=JSON.parse(canvas.dataset.points||"[]")}catch(_){};canvas.__series={points:pts,metrics:["v"],kind:canvas.dataset.kind||"number"};drawTrend(canvas)}
function palette(){const s=getComputedStyle(document.documentElement);return{line:s.getPropertyValue("--line").trim(),text:s.getPropertyValue("--muted").trim(),fg:s.getPropertyValue("--text").trim(),colors:[s.getPropertyValue("--primary").trim()||"#20cda9",s.getPropertyValue("--primary2").trim()||"#3a8cff","#8b6cf6","#e8a72e"]}}
function drawTrend(canvas,hover=-1){const data=canvas.__series;if(!data)return;const dpr=Math.max(1,devicePixelRatio||1),w=canvas.clientWidth||600,h=canvas.clientHeight||260;canvas.width=w*dpr;canvas.height=h*dpr;const c=canvas.getContext("2d");c.scale(dpr,dpr);c.clearRect(0,0,w,h);const p=palette(),all=data.points||[],zoom=canvas.__zoom||[0,Math.max(0,all.length-1)],pts=all.slice(zoom[0],zoom[1]+1),metrics=data.metrics||["v"],vals=[];pts.forEach(x=>metrics.forEach(m=>{const v=x[m];if(v!==null&&v!==undefined&&isFinite(Number(v)))vals.push(Number(v))}));if(!pts.length||!vals.length){c.fillStyle=p.text;c.font="13px sans-serif";c.fillText("所选范围暂无有效数据",18,32);return}let min=Math.min(...vals),max=Math.max(...vals);if(data.kind==="bytes"||data.kind==="number")min=Math.min(0,min);const span=Math.max(1,max-min),L=62,R=16,T=18,B=32;c.strokeStyle=p.line;c.lineWidth=1;c.fillStyle=p.text;c.font="11px sans-serif";for(let i=0;i<5;i++){const y=T+(h-T-B)*i/4;c.beginPath();c.moveTo(L,y);c.lineTo(w-R,y);c.stroke();c.fillText(fmt(max-span*i/4,data.kind),4,y+4)}metrics.forEach((m,mi)=>{c.strokeStyle=p.colors[mi%p.colors.length];c.lineWidth=2.4;c.beginPath();let started=false;pts.forEach((x,i)=>{const v=x[m];if(v===null||v===undefined||!isFinite(Number(v))){started=false;return}const px=L+(w-L-R)*(pts.length===1?.5:i/(pts.length-1)),py=T+(h-T-B)*(1-(Number(v)-min)/span);started?c.lineTo(px,py):c.moveTo(px,py);started=true});c.stroke()});c.fillStyle=p.text;if(pts[0])c.fillText(new Date(pts[0].t).toLocaleDateString("zh-CN",{timeZone:PTW_TZ}),L,h-9);if(pts.length>1){const label=new Date(pts.at(-1).t).toLocaleDateString("zh-CN",{timeZone:PTW_TZ});c.fillText(label,w-R-c.measureText(label).width,h-9)}if(hover>=0&&pts[hover]){const x=L+(w-L-R)*(pts.length===1?.5:hover/(pts.length-1));c.strokeStyle=p.fg;c.setLineDash([4,4]);c.beginPath();c.moveTo(x,T);c.lineTo(x,h-B);c.stroke();c.setLineDash([]);const lines=[new Date(pts[hover].t).toLocaleString("zh-CN",{timeZone:PTW_TZ}),...metrics.map(m=>`${metricName(m)}：${fmt(pts[hover][m],data.kind)}`)];const bw=Math.max(...lines.map(v=>c.measureText(v).width))+18,bh=lines.length*18+10,bx=Math.min(w-bw-4,Math.max(4,x+8)),by=6;c.fillStyle=document.documentElement.dataset.theme==="dark"?"rgba(8,17,31,.94)":"rgba(255,255,255,.96)";c.fillRect(bx,by,bw,bh);c.strokeStyle=p.line;c.strokeRect(bx,by,bw,bh);c.fillStyle=p.fg;lines.forEach((v,i)=>c.fillText(v,bx+9,by+17+i*18))}}
function metricName(m){return({uploaded:"上传",downloaded:"下载",upload_delta:"上传增量",download_delta:"下载增量",seeding:"做种数",seeding_size:"做种体积",bonus:"积分/魔力",ratio:"分享率",v:"数值"})[m]||m}
function bindChart(canvas){if(canvas.__bound)return;canvas.__bound=true;canvas.addEventListener("pointermove",e=>{const d=canvas.__series;if(!d?.points?.length)return;const z=canvas.__zoom||[0,d.points.length-1],n=z[1]-z[0]+1,x=e.offsetX,idx=Math.max(0,Math.min(n-1,Math.round((x-62)/(canvas.clientWidth-78)*(n-1))));drawTrend(canvas,idx)});canvas.addEventListener("pointerleave",()=>drawTrend(canvas));canvas.addEventListener("wheel",e=>{e.preventDefault();const d=canvas.__series;if(!d?.points?.length)return;let [a,b]=canvas.__zoom||[0,d.points.length-1],span=b-a+1,next=Math.max(4,Math.min(d.points.length,Math.round(span*(e.deltaY>0?1.25:.8)))),center=Math.round(a+(e.offsetX/canvas.clientWidth)*span);a=Math.max(0,Math.min(d.points.length-next,center-Math.round(next/2)));b=a+next-1;canvas.__zoom=[a,b];drawTrend(canvas)},{passive:false})}
function selected(select){const v=[...select.selectedOptions].map(x=>x.value);return !v.length||v.includes("all")?"all":v.join(",")}
function aggregate(payload){const allowed=new Set((payload.sites||[]).map(x=>x.id)),valid=payload.snapshots.filter(x=>x.valid&&allowed.has(x.site_id)).sort((a,b)=>new Date(a.collected_at)-new Date(b.collected_at)),range=(new Date(payload.to)-new Date(payload.from))/864e5,hourly=range<=7,buckets=new Map(),latest=new Map(),tz=payload.timezone||PTW_TZ,partsFmt=new Intl.DateTimeFormat("en-CA",{timeZone:tz,year:"numeric",month:"2-digit",day:"2-digit",hour:"2-digit",hourCycle:"h23"}),parts=d=>Object.fromEntries(partsFmt.formatToParts(d).map(x=>[x.type,x.value])),dayOf=d=>{const p=parts(d);return`${p.year}-${p.month}-${p.day}`};for(const x of valid){const d=new Date(x.collected_at),p=parts(d),key=hourly?`${p.year}-${p.month}-${p.day}T${p.hour}`:`${p.year}-${p.month}-${p.day}`;latest.set(x.site_id,x);const row={t:x.collected_at,uploaded:0,downloaded:0,seeding:null,seeding_size:null,bonus:0,ratio:0,_ratios:0,_seeding:0,_seedingSize:0};for(const v of latest.values()){row.uploaded+=v.uploaded;row.downloaded+=v.downloaded;row.bonus+=v.bonus;if(v.seeding_known){row.seeding=(row.seeding||0)+v.seeding;row._seeding++}if(v.seeding_size_known){row.seeding_size=(row.seeding_size||0)+v.seeding_size;row._seedingSize++}if(!v.ratio_inf){row.ratio+=v.ratio;row._ratios++}}row.ratio=row._ratios?row.ratio/row._ratios:0;buckets.set(key,row)}const points=[...buckets.values()].sort((a,b)=>new Date(a.t)-new Date(b.t));let currentDay="",baseline=null,lastDayEnd=null;for(const p of points){const day=dayOf(new Date(p.t));if(day!==currentDay){baseline=lastDayEnd||p;currentDay=day}p.upload_delta=Math.max(0,p.uploaded-baseline.uploaded);p.download_delta=Math.max(0,p.downloaded-baseline.downloaded);lastDayEnd=p}return points}
async function loadTrends(){const root=document.getElementById("trend-page");if(!root)return;const status=document.getElementById("trend-status"),charts=document.getElementById("trend-charts"),sel=document.getElementById("trend-sites"),active=document.querySelector("[data-days].active"),q=new URLSearchParams({sites:selected(sel),days:active?.dataset.days||"30"});const from=document.getElementById("trend-from").value,to=document.getElementById("trend-to").value;if(from)q.set("from",from);if(to)q.set("to",to);status.hidden=false;status.textContent="正在读取历史快照…";charts.hidden=true;try{const res=await fetch(root.dataset.api+"?"+q);if(!res.ok)throw new Error(await res.text());const data=await res.json(),points=aggregate(data);document.querySelectorAll(".trend-canvas").forEach(c=>{c.__zoom=null;c.__series={points,metrics:c.dataset.metrics.split(","),kind:c.dataset.kind};bindChart(c);drawTrend(c)});charts.hidden=false;const anomalies=data.snapshots.filter(x=>!x.valid),gaps=[];const by={};data.snapshots.filter(x=>x.valid).forEach(x=>(by[x.site_id]??=[]).push(x));Object.values(by).forEach(a=>a.sort((x,y)=>new Date(x.collected_at)-new Date(y.collected_at)).forEach((x,i)=>{if(i&&new Date(x.collected_at)-new Date(a[i-1].collected_at)>data.collection_minutes*150000)gaps.push(x)}));status.textContent=`${data.sites.length} 个站点 · ${data.snapshots.length} 个采集点 · ${anomalies.length} 个异常点 · ${gaps.length} 个缺失区间`;const marks=document.getElementById("trend-markers");marks.innerHTML=[...anomalies.slice(-10).map(x=>`<span class="marker anomaly">异常 · ${new Date(x.collected_at).toLocaleString("zh-CN",{timeZone:PTW_TZ})} · ${escapeHTML(x.error||"采集异常")}</span>`),...gaps.slice(-10).map(x=>`<span class="marker missing">缺失 · ${new Date(x.collected_at).toLocaleString("zh-CN",{timeZone:PTW_TZ})}</span>`)].join("")}catch(e){status.textContent="趋势读取失败："+e.message}}
function escapeHTML(s){return String(s).replace(/[&<>"']/g,c=>({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;"})[c])}
function initTrends(){const root=document.getElementById("trend-page");if(!root)return;const requested=new URLSearchParams(location.search).get("site"),select=document.getElementById("trend-sites");if(requested&&[...select.options].some(x=>x.value===requested)){[...select.options].forEach(x=>x.selected=x.value===requested)}document.querySelectorAll("[data-days]").forEach(b=>b.onclick=()=>{document.querySelectorAll("[data-days]").forEach(x=>x.classList.remove("active"));b.classList.add("active");document.getElementById("trend-from").value="";document.getElementById("trend-to").value="";loadTrends()});document.getElementById("trend-apply").onclick=loadTrends;select.onchange=loadTrends;loadTrends()}
let reportData=null;
async function initReports(){const root=document.getElementById("report-page");if(!root)return;try{const res=await fetch(root.dataset.api);if(!res.ok)throw new Error(await res.text());reportData=await res.json();await document.fonts.ready;drawReport()}catch(e){document.getElementById("report-status").textContent="报告数据读取失败："+e.message;return}document.getElementById("report-preview").onclick=drawReport;document.getElementById("report-download").onclick=downloadReport;root.querySelectorAll("input,select").forEach(x=>x.addEventListener("change",drawReport))}
function reportConfig(){const q=id=>document.getElementById(id);return{template:q("report-template").value,sites:selected(q("report-sites")),format:q("report-format").value,scale:+q("report-scale").value,orientation:q("report-orientation").value,theme:q("report-theme").value,color:q("report-color").value,title:q("report-title").value,watermark:q("report-watermark").value,hideUsername:q("hide-username").checked,hideUID:q("hide-uid").checked,hideSite:q("hide-site").checked,hideTime:q("hide-time").checked,metrics:[...document.querySelectorAll("[data-metric]:checked")].map(x=>x.dataset.metric)}}
function roundRect(c,x,y,w,h,r,fill,stroke){c.beginPath();c.roundRect(x,y,w,h,r);if(fill){c.fillStyle=fill;c.fill()}if(stroke){c.strokeStyle=stroke;c.stroke()}}
function drawReport(){if(!reportData)return;const cfg=reportConfig(),canvas=document.getElementById("report-canvas"),portrait=cfg.orientation==="portrait",W=portrait?720:1280,count=cfg.sites==="all"?reportData.sites.length:reportData.sites.filter(x=>cfg.sites.split(",").includes(x.id)).length,rows=Math.ceil(Math.max(1,count)/(portrait?1:2)),H=cfg.template==="profile"?Math.max(portrait?1500:820,360+rows*223):Math.max(portrait?1180:720,520+rows*198),scale=cfg.scale;canvas.width=W*scale;canvas.height=H*scale;canvas.style.aspectRatio=W+"/"+H;const c=canvas.getContext("2d");c.scale(scale,scale);const dark=cfg.theme!=="light",bg=dark?"#08111f":"#f4f8fc",panel=dark?"#111f31":"#ffffff",text=dark?"#edf5ff":"#10233d",muted=dark?"#91a5be":"#718198",line=dark?"#263951":"#dce6f0",accent=cfg.color;c.fillStyle=bg;c.fillRect(0,0,W,H);const grad=c.createLinearGradient(0,0,W,H);grad.addColorStop(0,accent+"44");grad.addColorStop(.45,"transparent");grad.addColorStop(1,"#3a8cff22");c.fillStyle=grad;c.fillRect(0,0,W,H);c.font='700 18px "Noto Sans SC","Microsoft YaHei",sans-serif';c.fillStyle=accent;c.fillText("PTWATCH PRO · "+cfg.template.toUpperCase(),48,55);c.font='800 38px "Noto Sans SC","Microsoft YaHei",sans-serif';c.fillStyle=text;c.fillText(cfg.title||"PT 数据报告",48,105);if(!cfg.hideTime){c.font='14px "Noto Sans SC","Microsoft YaHei",sans-serif';c.fillStyle=muted;c.fillText("更新于 "+new Date().toLocaleString("zh-CN",{timeZone:PTW_TZ}),48,135)}const chosen=cfg.sites==="all"?reportData.sites:reportData.sites.filter(x=>cfg.sites.split(",").includes(x.id)),snaps=reportData.snapshots.filter(x=>x.valid),latest=new Map();snaps.forEach(x=>{if(chosen.some(s=>s.id===x.site_id))latest.set(x.site_id,x)});let y=175;if(cfg.template==="profile"){const totals=[...latest.values()].reduce((a,v)=>(a.up+=v.uploaded,a.down+=v.downloaded,a.seed+=v.seeding,a.size+=v.seeding_size,a),{up:0,down:0,seed:0,size:0});roundRect(c,42,y,W-84,125,20,panel,line);c.fillStyle=muted;c.font="13px Noto Sans SC,sans-serif";c.fillText("站点总览",68,y+30);[["总上传",formatBytes(totals.up)],["总下载",formatBytes(totals.down)],["做种数",String(totals.seed)],["做种体积",formatBytes(totals.size)]].forEach((v,i)=>{const x=68+i*(W-136)/4;c.fillStyle=muted;c.font="12px sans-serif";c.fillText(v[0],x,y+62);c.fillStyle=text;c.font="700 18px sans-serif";c.fillText(v[1],x,y+89)});y+=145}if(cfg.template!=="profile"){const pts=aggregate({...reportData,sites:chosen,snapshots:snaps.filter(x=>latest.has(x.site_id))});roundRect(c,42,y,W-84,250,22,panel,line);c.font='700 18px sans-serif';c.fillStyle=text;c.fillText(cfg.template==="monthly"?"本月增长趋势":"综合趋势",68,y+38);const vals=pts.map(x=>x.uploaded),max=Math.max(1,...vals),min=Math.min(...vals,0);c.strokeStyle=accent;c.lineWidth=4;c.beginPath();pts.forEach((p,i)=>{const x=70+(W-140)*(pts.length<2?.5:i/(pts.length-1)),py=y+210-150*(p.uploaded-min)/(max-min||1);i?c.lineTo(x,py):c.moveTo(x,py)});c.stroke();if(cfg.template==="monthly"&&pts.length){const first=pts[0],last=pts.at(-1),growth=chosen.map(s=>{const a=snaps.filter(x=>x.site_id===s.id);return{name:s.name,v:a.length?Math.max(0,a.at(-1).uploaded-a[0].uploaded):0}}).sort((a,b)=>b.v-a.v);c.fillStyle=muted;c.font='13px "Noto Sans SC","Microsoft YaHei",sans-serif';c.fillText("本月上传 +"+formatBytes(Math.max(0,last.uploaded-first.uploaded)),68,y+66);c.fillText("本月下载 +"+formatBytes(Math.max(0,last.downloaded-first.downloaded)),68,y+88);c.fillText("增长最快："+(growth[0]?.name||"—")+"  +"+formatBytes(growth[0]?.v||0),68,y+110);c.fillText("里程碑：总上传 "+formatBytes(last.uploaded),68,y+132)}y+=285}const cols=portrait?1:2,cardW=(W-84-(cols-1)*18)/cols,cardH=cfg.template==="profile"?205:180;const ranked=[...chosen].sort((a,b)=>(latest.get(b.id)?.uploaded||0)-(latest.get(a.id)?.uploaded||0));ranked.forEach((site,i)=>{const x=42+(i%cols)*(cardW+18),cy=y+Math.floor(i/cols)*(cardH+18),st=latest.get(site.id);roundRect(c,x,cy,cardW,cardH,18,panel,line);c.fillStyle=accent;c.fillRect(x,cy,5,cardH);c.font='700 20px "Noto Sans SC","Microsoft YaHei",sans-serif';c.fillStyle=text;c.fillText((cfg.template==="monthly"?`#${i+1} `:"")+(cfg.hideSite?`站点 ${i+1}`:site.name),x+24,cy+35);c.font='13px "Noto Sans SC","Microsoft YaHei",sans-serif';c.fillStyle=muted;if(!cfg.hideUsername)c.fillText("用户："+(st?.username||"—"),x+24,cy+60);if(!cfg.hideUID)c.fillText("UID："+(st?.uid||"—"),x+cardW-150,cy+60);c.fillText("加入："+new Date(site.created_at).toLocaleDateString("zh-CN",{timeZone:PTW_TZ}),x+24,cy+82);if(!st){c.fillText("暂无有效采集数据",x+24,cy+100);return}const metrics=cfg.metrics.slice(0,6);metrics.forEach((m,j)=>{const mx=x+24+(j%3)*(cardW-48)/3,my=cy+108+Math.floor(j/3)*48;c.fillStyle=muted;c.font='12px sans-serif';c.fillText(metricName(m),mx,my);c.fillStyle=text;c.font='700 15px sans-serif';c.fillText(fmt(st[m],m.includes("uploaded")||m.includes("downloaded")||m==="seeding_size"?"bytes":m==="ratio"?"ratio":"number"),mx,my+23)})});const footer=H-35;c.fillStyle=muted;c.font='12px sans-serif';c.fillText(cfg.watermark||"Generated by PTWatch Pro",48,footer);c.textAlign="right";c.fillText(`${chosen.length} sites · ${snaps.length} snapshots`,W-48,footer);c.textAlign="left";document.getElementById("report-status").textContent=`${W} × ${H} · ${scale}× · ${cfg.format.toUpperCase()}`}
function downloadReport(){drawReport();const cfg=reportConfig(),canvas=document.getElementById("report-canvas"),mime=cfg.format==="webp"?"image/webp":"image/png";canvas.toBlob(blob=>{if(!blob)return;const a=document.createElement("a"),safe=(cfg.title||"PTWatch-Report").replace(/[<>:"/\\|?*\x00-\x1f]/g,"_").slice(0,80);a.href=URL.createObjectURL(blob);a.download=safe+"."+cfg.format;a.click();setTimeout(()=>URL.revokeObjectURL(a.href),2000)},mime,.94)}
function drawAll(){document.querySelectorAll(".pt-chart").forEach(drawChart);document.querySelectorAll(".trend-canvas").forEach(c=>drawTrend(c));if(reportData)drawReport()}
function initSiteForm(){
  const form=document.querySelector("form[data-site-form]");
  if(!form)return;
  const preset=form.querySelector("[data-site-preset]"),search=form.querySelector("[data-site-preset-search]"),plugin=form.querySelector('[name="plugin_id"]'),base=form.querySelector('[name="base_url"]'),name=form.querySelector('[name="name"]');
  const pluginLabel=form.querySelector("[data-plugin-label]"),authLabel=form.querySelector("[data-auth-label]");
  const has={cookie:form.dataset.hasCookie==="true",api_key:form.dataset.hasApiKey==="true"};
  const options=[...preset.options].map(option=>option.cloneNode(true));
  let activePreset=preset.value;
  const hostOf=raw=>{try{return new URL(raw.includes("://")?raw:"https://"+raw).hostname.toLowerCase()}catch(_){return""}};
  const domainsOf=option=>(option?.dataset.domains||"").split(",").map(x=>x.trim().toLowerCase()).filter(Boolean);
  const matches=(host,domain)=>host===domain||host.endsWith("."+domain);
  const disable=(root,value)=>root.querySelectorAll("input,textarea,select").forEach(input=>input.disabled=value);
  const findByValue=value=>options.find(option=>option.value===value);
  const findByHost=host=>host?options.find(option=>domainsOf(option).some(domain=>matches(host,domain))):null;
  const selectValue=value=>{const option=[...preset.options].find(item=>item.value===value);if(option){preset.value=value;return option}return null};

  function render(setDefaults=false){
    const option=preset.selectedOptions[0]||findByValue(preset.value);
    if(!option)return;
    activePreset=option.value;
    const auth=option.dataset.authMethod||"cookie";
    plugin.value=option.dataset.pluginId||"generic-nexusphp";
    pluginLabel.textContent=plugin.value;
    authLabel.textContent=auth==="api_key"?"API Key 认证":"Cookie 认证";
    form.querySelectorAll("[data-auth-panel]").forEach(panel=>{
      const active=panel.dataset.authPanel===auth;
      panel.hidden=!active;
      disable(panel,!active);
      const credential=panel.querySelector('[name="cookie"],[name="api_key"]');
      if(credential)credential.required=active&&!has[auth];
    });
    form.querySelectorAll("[data-cookie-only]").forEach(section=>{const hidden=auth==="api_key";section.hidden=hidden;disable(section,hidden)});
    if(!base.dataset.autoValue&&base.value===option.dataset.defaultUrl)base.dataset.autoValue=base.value;
    if(!name.dataset.autoValue&&name.value===option.textContent.trim())name.dataset.autoValue=name.value;
    if(setDefaults){
      const fallback=option.dataset.defaultUrl||"";
      if(fallback&&(!base.value.trim()||base.value===base.dataset.autoValue)){base.value=fallback;base.dataset.autoValue=fallback}
      if(!name.value.trim()||name.value===name.dataset.autoValue){name.value=option.textContent.trim();name.dataset.autoValue=name.value}
    }
  }

  // Safari 对隐藏 option 支持不一致，因此搜索时重建列表，保证 iOS 也能筛选。
  search.addEventListener("input",()=>{
    const needle=search.value.trim().toLowerCase();
    const visible=options.filter(option=>!needle||`${option.textContent} ${option.dataset.keywords||""} ${option.dataset.domains||""} ${option.dataset.pluginId||""}`.toLowerCase().includes(needle));
    preset.replaceChildren(...visible.map(option=>option.cloneNode(true)));
    if(selectValue(activePreset))return;
    if(visible.length===1){preset.value=visible[0].value;render(true)}else{preset.selectedIndex=-1}
  });
  preset.addEventListener("change",()=>render(true));
  base.addEventListener("input",()=>{
    const matched=findByHost(hostOf(base.value));
    if(matched&&preset.value!==matched.value){
      if(![...preset.options].some(option=>option.value===matched.value)){preset.append(matched.cloneNode(true))}
      preset.value=matched.value;
      render(false);
    }
  });
  const initial=findByHost(hostOf(base.value));
  if(initial&&plugin.value==="generic-nexusphp"&&initial.dataset.pluginId!=="generic-nexusphp"){
    if(![...preset.options].some(option=>option.value===initial.value)){preset.append(initial.cloneNode(true))}
    preset.value=initial.value;
  }
  render(false);
}
function initUpgradeWait(){const root=document.getElementById("upgrade-wait");if(!root)return;const status=document.getElementById("upgrade-wait-status"),started=Date.now();let attempts=0;const poll=async()=>{attempts++;try{const res=await fetch(root.dataset.health+"?upgrade="+Date.now(),{cache:"no-store"});if(res.ok){const data=await res.json();if(data.version===root.dataset.version){status.textContent=`升级成功，当前版本 v${data.version}。正在返回登录页…`;setTimeout(()=>location.replace(root.dataset.target+"?flash="+encodeURIComponent(`已升级到 v${data.version}`)),900);return}}}catch(_){}if(Date.now()-started>120000){status.textContent="服务尚未恢复。若升级程序启动失败，系统会自动回滚；请刷新页面查看当前版本。";return}status.textContent=`正在重启并检查新版本…（${attempts}）`;setTimeout(poll,1200)};setTimeout(poll,1500)}
window.addEventListener("resize",()=>{clearTimeout(window.__ptwrt);window.__ptwrt=setTimeout(drawAll,120)});
document.addEventListener("DOMContentLoaded",()=>{document.querySelector('meta[name="theme-color"]')?.setAttribute("content",document.documentElement.dataset.theme==="dark"?"#08111f":"#f4f8fc");document.querySelectorAll(".pt-chart").forEach(drawChart);(window.__PTW_BOOT_ERRORS||[]).forEach(reportClientError);window.__PTW_BOOT_ERRORS=[];initSiteForm();initTrends();initReports();initUpgradeWait();initPWA()});
