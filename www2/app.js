// Behaviour for the qwid.org landing page.
//
// Extracted from two inline <script> blocks in index.html so that the
// Content-Security-Policy in deploy/security-headers-landing.conf can name
// script-src 'self' without 'unsafe-inline'. Order is preserved: the contact
// form handler came first, the stats/nav block second.

(function(){
  const form = document.getElementById('contactForm');
  const status = document.getElementById('cfStatus');
  if(!form) return;
  form.addEventListener('submit', async function(e){
    e.preventDefault();
    const btn = form.querySelector('.cf-submit');
    btn.disabled = true;
    btn.textContent = 'Sending…';
    status.style.display = 'none';
    const data = {
      name:    document.getElementById('cfName').value.trim(),
      email:   document.getElementById('cfEmail').value.trim(),
      subject: document.getElementById('cfSubject').value.trim(),
      message: document.getElementById('cfMessage').value.trim(),
    };
    try {
      const res = await fetch(API_BASE+'/api/contact', {
        method:'POST',
        headers:{'Content-Type':'application/json'},
        body: JSON.stringify(data),
        signal: AbortSignal.timeout(10000),
      });
      const json = await res.json();
      if(res.ok && json.success){
        status.className = 'cf-status ok';
        status.textContent = 'Message sent! We will get back to you soon.';
        form.reset();
      } else {
        status.className = 'cf-status err';
        status.textContent = json.error || 'Failed to send message.';
      }
    } catch(err){
      status.className = 'cf-status err';
      status.textContent = 'Network error — please try again.';
    }
    status.style.display = 'block';
    btn.disabled = false;
    btn.textContent = 'Send Message';
  });
})();

// ===================== LIVE STATS =====================
const API_BASE = 'https://explorer.qwid.org';

function formatNumber(n){
  if(typeof n !== 'number') n = parseFloat(n)||0;
  return n.toLocaleString('en-US', {maximumFractionDigits:2});
}

function setEl(id, val){
  const el = document.getElementById(id);
  if(el) el.textContent = val;
}

async function fetchStats(){
  try{
    const res = await fetch(API_BASE+'/api/stats',{signal:AbortSignal.timeout(8000)});
    if(!res.ok) return;
    const d = await res.json();
    if(d.height != null)     setEl('statHeight',    '#'+formatNumber(d.height));
    if(d.supply != null)     setEl('statSupply',     formatNumber(d.supply));
    const staked = d.staked ?? d.totalStaked;
    const validators = d.validators ?? d.activeValidators;
    if(staked != null)     setEl('statStaked',     formatNumber(staked));
    if(validators != null) setEl('statValidators', validators);
  } catch(e){
    // Network unavailable during static hosting — silently ignore
  }
}

async function fetchDay(){
  try{
    const res = await fetch(API_BASE+'/api/stats/daily',{signal:AbortSignal.timeout(8000)});
    if(!res.ok) return;
    const d = await res.json();
    if(Number.isFinite(d.transactions)) setEl('statTx', formatNumber(d.transactions));
  } catch(e){
    // As above: keep what is shown
  }
}

fetchStats();
setInterval(fetchStats, 15000);
fetchDay();
setInterval(fetchDay, 60000);

const nav = document.getElementById('mainNav');
const menu = document.getElementById('navHamburger');
function setMenu(open) {
  nav.classList.toggle('open', open);
  menu.setAttribute('aria-expanded', String(open));
}
menu.addEventListener('click', () => setMenu(!nav.classList.contains('open')));
nav.querySelectorAll('a').forEach(link => link.addEventListener('click', () => setMenu(false)));
document.addEventListener('keydown', e => {
  if (e.key === 'Escape' && nav.classList.contains('open')) { setMenu(false); menu.focus(); }
});
document.querySelectorAll('.faq-q').forEach(button => {
  button.setAttribute('aria-expanded', 'false');
  button.addEventListener('click', () => {
    const open = button.closest('.faq-item').classList.toggle('open');
    button.setAttribute('aria-expanded', String(open));
  });
});
// ===================== TIME-ON-PAGE HEARTBEAT =====================
// While this page is visible, every 15 s the browser sends
//   GET /hb?t=<seconds visible since the previous heartbeat>&p=<path>
// and one final heartbeat when the tab is hidden or closed. No identifier
// is sent and nothing is stored on the device: the request carries only
// the elapsed time, and it lands in the same Apache access log as every
// other request. deploy/apache-visit-stats.py sums it per IP+User-Agent
// session (30-minute gap). privacy.html describes this under "Server logs";
// keep the two in sync. deploy/security-headers-landing.conf answers /hb
// with 204; without that rule Apache answers 404, which is logged all the
// same, so the status of the reply does not matter here.
(function(){
  if(typeof fetch !== 'function' || typeof document.visibilityState !== 'string') return;
  const INTERVAL_MS = 15000;
  const MAX_DELTA_S = 60;
  let visibleSince = null;
  let timer = null;

  function send(seconds){
    if(seconds <= 0) return;
    const url = '/hb?t=' + Math.min(seconds, MAX_DELTA_S) +
      '&p=' + encodeURIComponent(location.pathname);
    try{
      fetch(url, {method:'GET', keepalive:true, cache:'no-store', credentials:'omit'})
        .catch(()=>{});
    }catch(e){ /* ignore */ }
  }
  function flush(){
    if(visibleSince === null) return;
    const now = Date.now();
    send(Math.round((now - visibleSince) / 1000));
    visibleSince = now;
  }
  function start(){
    if(timer !== null) return;
    visibleSince = Date.now();
    timer = setInterval(flush, INTERVAL_MS);
  }
  function stop(){
    if(timer === null) return;
    clearInterval(timer);
    timer = null;
    flush();
    visibleSince = null;
  }

  document.addEventListener('visibilitychange', ()=>{
    if(document.visibilityState === 'visible') start(); else stop();
  });
  window.addEventListener('pagehide', stop);
  if(document.visibilityState === 'visible') start();
})();

// A projection of the Fibonacci sphere from the Horizon header.
(() => {
  const canvas = document.getElementById('globe');
  const ctx = canvas.getContext('2d');
  if (!ctx) return;
  const motion = matchMedia('(prefers-reduced-motion: reduce)');
  const points = Array.from({length:420}, (_, i) => {
    const y = 1 - 2 * (i + .5) / 420, r = Math.sqrt(1 - y*y);
    const a = i * Math.PI * (3 - Math.sqrt(5));
    return [r*Math.cos(a), y, r*Math.sin(a)];
  });
  let pointer = 0, visible = true, frame = 0;
  function draw(time) {
    frame = 0;
    const w = canvas.clientWidth, h = canvas.clientHeight;
    if (!w || !h) return;
    const d = Math.min(devicePixelRatio, 2);
    if (canvas.width !== Math.round(w*d) || canvas.height !== Math.round(h*d)) {
      canvas.width = Math.round(w*d); canvas.height = Math.round(h*d);
    }
    ctx.setTransform(d,0,0,d,0,0);
    ctx.clearRect(0,0,w,h);
    const R = Math.min(w*.365,h*.36), angle = motion.matches ? .4 : time*.000095 + pointer*.45;
    ctx.save(); ctx.translate(w/2,h/2);
    const ring = (rx, ry, tilt) => {
      ctx.beginPath(); ctx.ellipse(0,0,rx,ry,tilt,0,Math.PI*2); ctx.stroke();
    };
    ctx.strokeStyle = '#935e3d90';
    ring(R*1.36,R*.32,-.53); ring(R*1.21,R*.41,.59);
    const p = points.map(([x,y,z]) => {
      const px=x*Math.cos(angle)-z*Math.sin(angle), depth=x*Math.sin(angle)+z*Math.cos(angle);
      return [px*R,(y*.96-depth*.28)*R,depth*.96+y*.28];
    });
    ctx.lineWidth=.85;
    for(let i=0;i<p.length;i++){
      const [x,y,z]=p[i];
      for(const gap of [13,21,34]){
        const b=p[i+gap];
        if(!b || Math.hypot(x-b[0],y-b[1])>R*.29 || z+b[2]<-.25) continue;
        ctx.strokeStyle='rgba(128,62,33,'+(.15+Math.max(0,z+b[2])*.17)+')';
        ctx.beginPath();ctx.moveTo(x,y);ctx.lineTo(b[0],b[1]);ctx.stroke();
      }
    }
    p.sort((a,b)=>a[2]-b[2]).forEach(([x,y,z],i)=>{
      const front=(z+1)/2;
      ctx.fillStyle=i%17===0?'#ab5837':'rgba(107,52,32,'+(.2+front*.7)+')';
      ctx.beginPath();ctx.arc(x,y,.9+front*1.75,0,2*Math.PI);ctx.fill();
    });
    ctx.restore();
    if(visible && !document.hidden && !motion.matches) frame=requestAnimationFrame(draw);
  }
  function refresh(){cancelAnimationFrame(frame);frame=requestAnimationFrame(draw)}
  canvas.addEventListener('pointermove',e=>{pointer=(e.clientX-canvas.getBoundingClientRect().left)/canvas.clientWidth-.5});
  canvas.addEventListener('pointerleave',()=>{pointer=0});
  new IntersectionObserver(([entry])=>{visible=entry.isIntersecting;refresh()}).observe(canvas);
  new ResizeObserver(refresh).observe(canvas);
  motion.addEventListener('change',refresh);
  document.addEventListener('visibilitychange',refresh);
})();

// The light design's staggered dot field, drawn only across the visible viewport.
(() => {
  const canvas = document.getElementById('page-dots');
  const ctx = canvas.getContext('2d');
  if (!ctx) return;

  const reducedMotion = matchMedia('(prefers-reduced-motion: reduce)');
  let pointer = null;
  let frame = 0;

  function draw(timestamp) {
    frame = 0;
    if (document.hidden) return;
    const w = canvas.clientWidth, h = canvas.clientHeight;
    if (!w || !h) return;
    const scale = Math.min(window.devicePixelRatio || 1, 2);
    const width = Math.round(w * scale), height = Math.round(h * scale);
    if (canvas.width !== width || canvas.height !== height) {
      canvas.width = width;
      canvas.height = height;
    }
    ctx.setTransform(scale, 0, 0, scale, 0, 0);
    ctx.clearRect(0, 0, w, h);
    const still = reducedMotion.matches;
    const t = still ? 0 : timestamp / 1000;
    const px = pointer && !still ? pointer.x : w * (.7 + .2 * Math.cos(t * .35));
    const py = pointer && !still ? pointer.y : h * (.4 + .24 * Math.sin(t * .5));
    const spacing = 34, rowHeight = spacing * .866;

    for (let row = 0; row * rowHeight < h + spacing; row++) {
      for (let col = -1; col * spacing < w + spacing; col++) {
        const x0 = col * spacing + (row % 2) * spacing / 2;
        const y0 = row * rowHeight;
        const wave = Math.sin(x0 * .011 + t * .8) + Math.cos(y0 * .015 - t * .6);
        let x = x0 + wave * 3, y = y0 + wave * 4;
        const dx = x - px, dy = y - py, distance = Math.hypot(dx, dy) || 1;
        const influence = Math.max(0, 1 - distance / 210);
        const push = influence * influence * 22 / distance;
        x += dx * push;
        y += dy * push;
        if (influence > .5) {
          ctx.globalAlpha = (influence - .5) * .9;
          ctx.strokeStyle = '#9F4A32';
          ctx.beginPath();
          ctx.moveTo(x, y);
          ctx.lineTo(px, py);
          ctx.stroke();
        }
        ctx.globalAlpha = .48 + .52 * influence;
        ctx.fillStyle = influence > .02 ? '#9F4A32' : '#715642';
        ctx.beginPath();
        ctx.arc(x, y, 1.7 + influence * 2.8 + (wave + 2) * .22, 0, 2 * Math.PI);
        ctx.fill();
      }
    }
    ctx.globalAlpha = 1;
    if (!still) frame = requestAnimationFrame(draw);
  }

  function refresh() {
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(draw);
  }
  window.addEventListener('pointermove', e => { pointer = {x: e.clientX, y: e.clientY}; }, {passive:true});
  function clearPointer() { pointer = null; }
  document.documentElement.addEventListener('pointerleave', clearPointer);
  window.addEventListener('pointercancel', clearPointer);
  window.addEventListener('pointerup', e => { if (e.pointerType === 'touch') clearPointer(); });
  window.addEventListener('blur', clearPointer);
  new ResizeObserver(refresh).observe(canvas);
  reducedMotion.addEventListener('change', refresh);
  document.addEventListener('visibilitychange', refresh);
  refresh();
})();
