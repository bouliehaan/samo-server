(function(){let e=`samo-token`,t=localStorage.getItem(e)||``,n=null,r=document.getElementById(`step-card`),i=document.getElementById(`progress`);function a(e){let t=[`admin`,`libraries`,`scan`,`done`];Array.from(i.children).forEach(n=>{n.classList.remove(`active`,`done`);let r=t.indexOf(n.dataset.step),i=t.indexOf(e);r<i?n.classList.add(`done`):r===i&&n.classList.add(`active`)})}async function o(){let e=await fetch(`/api/v1/setup/status`);if(!e.ok)throw Error(`status `+e.status);n=await e.json(),a(n.currentStep);let t={admin:`1 OF 3`,libraries:`2 OF 3`,scan:`3 OF 3`,done:`COMPLETE`}[n.currentStep]||`—`;document.getElementById(`hostStatus`).querySelector(`.status-text`).textContent=`SETUP · STEP `+t,S()}async function s(e,n){n||={},n.headers=n.headers||{},n.body&&(n.headers[`Content-Type`]=`application/json`),t&&(n.headers.Authorization=`Bearer `+t);let r=await fetch(e,n);if(r.status===204)return null;let i=await r.json().catch(()=>({}));if(!r.ok)throw Error(i.error||`request failed: `+r.status);return i}function c(e){let t=r.querySelector(`.error-line`);if(t&&t.remove(),!e)return;let n=document.createElement(`div`);n.className=`error-line`,n.textContent=`× `+e,r.appendChild(n)}function l(e){return String(e||``).replace(/[&<>"]/g,e=>({"&":`&amp;`,"<":`&lt;`,">":`&gt;`,'"':`&quot;`})[e])}function u(){r.innerHTML=`
        <div class="card-head"><span class="caret">&gt;</span> CREATE YOUR ACCOUNT</div>
        <h2>Pick a username and password.</h2>
        <p class="lede">This is how you'll sign in. Nothing leaves your machine — samo stores credentials locally.</p>
        <div class="form-row-split">
          <label class="field">
            <span class="field-label">USERNAME</span>
            <input type="text" id="adminUsername" autocomplete="username" placeholder="admin">
          </label>
          <label class="field">
            <span class="field-label">PASSWORD</span>
            <input type="password" id="adminPassword" autocomplete="new-password" placeholder="8+ characters">
          </label>
        </div>
        <div class="actions">
          <button class="btn primary" id="adminSubmit">CREATE ACCOUNT &rarr;</button>
        </div>
      `;let n=()=>{let n=document.getElementById(`adminUsername`).value.trim(),r=document.getElementById(`adminPassword`).value;if(c(``),!n)return c(`username is required`);if(r.length<8)return c(`password must be at least 8 characters`);let i=document.getElementById(`adminSubmit`);i.disabled=!0,i.textContent=`CREATING…`,s(`/api/v1/setup/admin`,{method:`POST`,body:JSON.stringify({username:n,password:r})}).then(n=>(t=n.token,localStorage.setItem(e,t),document.getElementById(`hostSession`).textContent=`SIGNED IN · `+n.user.username.toUpperCase(),o())).catch(e=>{i.disabled=!1,i.textContent=`CREATE ACCOUNT →`,c(e.message)})};document.getElementById(`adminSubmit`).addEventListener(`click`,n),document.getElementById(`adminPassword`).addEventListener(`keydown`,e=>{e.key===`Enter`&&n()})}let d=[],f=[];async function p(){try{let e=await s(`/api/v1/podcasts/feeds?limit=50`,{method:`GET`});f=e&&e.items||[]}catch{f=[]}m()}function m(){let e=document.querySelector(`.feeds-attached-body`),t=document.querySelector(`.feeds-attached-head .count`);e&&(t&&(t.textContent=f.length+` ADDED`),f.length===0?e.innerHTML=`<div class="libs-empty">// no rss feeds yet · optional — add subscriptions for remote podcasts</div>`:(e.innerHTML=``,f.forEach(t=>{let n=document.createElement(`div`);n.className=`lib-row`;let r=t.autoDownloadEnabled?` · AUTO-DOWNLOAD ON`:``;n.innerHTML=`<div class="lib-main"><div class="lib-name">`+l(t.title||t.feedUrl)+`</div><div class="lib-path">`+l(t.feedUrl)+r+`</div></div>`,e.appendChild(n)})))}async function h(e){g(await s(`/api/v1/setup/directories`+(e?`?path=`+encodeURIComponent(e):``),{method:`GET`}))}function g(e){let t=document.querySelector(`.browser-list`),n=document.querySelector(`.browser-head .value`);if(!t||!n)return;n.textContent=e.path||`SUGGESTED LOCATIONS`,t.innerHTML=``,(e.entries||[]).forEach(e=>{let n=document.createElement(`div`);n.className=`browser-row`+(e.isParent?` is-parent`:``);let r=document.createElement(`div`);r.textContent=e.isParent?`.. /`:e.name;let i=document.createElement(`div`);i.className=`meta`,i.textContent=e.isParent?`PARENT`:e.isRoot?`SHORTCUT`:e.itemCount?e.itemCount+` ITEMS`:`EMPTY`,n.appendChild(r),n.appendChild(i),n.addEventListener(`click`,()=>h(e.path)),t.appendChild(n)});let r=document.getElementById(`libraryPath`);if(r&&e.path){r.value=e.path;let t=document.getElementById(`libraryName`);if(t&&!t.dataset.touched){let n=e.path.split(`/`).filter(Boolean);t.placeholder=n.length?n[n.length-1]:`autodetect`}}}async function _(){try{let e=await s(`/api/v1/libraries`,{method:`GET`});d=e&&e.items||[]}catch(e){d=[],c(e.message)}v();let e=document.getElementById(`librariesContinue`);e&&(e.disabled=d.length===0);let t=document.querySelector(`.libs-attached-head .count`);t&&(t.textContent=d.length+` ATTACHED`)}function v(){let e=document.querySelector(`.libs-attached-body`);e&&(d.length===0?e.innerHTML=`<div class="libs-empty">// no folders attached yet · pick one below and samo will index it on the next step</div>`:(e.innerHTML=``,d.forEach(t=>{let n=document.createElement(`div`);n.className=`lib-row`;let r=t.kind===`mixed`?`MIXED`:t.kind===`music`?`MUSIC`:t.kind===`audiobook`?`AUDIOBOOKS`:t.kind===`podcast`?`PODCASTS`:t.kind.toUpperCase();n.innerHTML=`<div class="lib-main"><div class="lib-name">`+l(t.name)+`<span class="kind-chip">`+r+`</span></div><div class="lib-path">`+l(t.path)+`</div></div><button class="btn-remove" title="Remove" data-id="`+l(t.id)+`">×</button>`,e.appendChild(n)}),e.querySelectorAll(`.btn-remove`).forEach(e=>{e.addEventListener(`click`,async e=>{let t=e.currentTarget.getAttribute(`data-id`);try{await s(`/api/v1/libraries/`+encodeURIComponent(t),{method:`DELETE`}),await _(),await o()}catch(e){c(e.message)}})})))}function y(){r.innerHTML=`
        <div class="card-head"><span class="caret">&gt;</span> ATTACH YOUR MEDIA</div>
        <h2>Where is your stuff?</h2>
        <p class="lede">Add one or more folders. <strong>Mixed</strong> auto-detects music vs. audiobooks per subfolder — pick that if you have a single folder with everything, or you're not sure.</p>

        <div class="libs-shell">
          <div class="libs-attached">
            <div class="libs-attached-head">
              <span class="label">ATTACHED LIBRARIES</span>
              <span class="count">0 ATTACHED</span>
            </div>
            <div class="libs-attached-body"></div>
          </div>

          <div class="libs-add">
            <div class="libs-add-head">+ ADD A FOLDER</div>
            <div class="libs-add-body">
              <div class="browser-shell">
                <div class="browser-head"><span class="label">PATH</span><span class="value">SUGGESTED LOCATIONS</span></div>
                <div class="browser-list"></div>
              </div>
              <label class="field">
                <span class="field-label">PATH</span>
                <input type="text" id="libraryPath" placeholder="/srv/media">
              </label>
              <div class="form-row-split">
                <label class="field">
                  <span class="field-label">KIND</span>
                  <select id="libraryKind">
                    <option value="mixed">MIXED (AUTO-DETECT)</option>
                    <option value="music">MUSIC ONLY</option>
                    <option value="audiobook">AUDIOBOOKS</option>
                    <option value="podcast">PODCASTS</option>
                  </select>
                </label>
                <label class="field">
                  <span class="field-label">NAME (OPTIONAL)</span>
                  <input type="text" id="libraryName" placeholder="autodetect">
                </label>
              </div>
              <div class="actions">
                <button class="btn primary" id="libraryAdd">+ ATTACH THIS FOLDER</button>
              </div>
            </div>
          </div>

          <div class="libs-add" style="margin-top: 18px;">
            <div class="libs-add-head">+ PODCAST RSS FEEDS (OPTIONAL)</div>
            <div class="libs-add-body">
              <div class="feeds-attached">
                <div class="feeds-attached-head">
                  <span class="label">ADDED FEEDS</span>
                  <span class="count">0 ADDED</span>
                </div>
                <div class="feeds-attached-body"></div>
              </div>
              <label class="field">
                <span class="field-label">FEED URL</span>
                <input type="url" id="podcastFeedURL" placeholder="https://example.com/feed.xml">
              </label>
              <label class="field">
                <span class="field-label">TITLE (OPTIONAL)</span>
                <input type="text" id="podcastFeedTitle" placeholder="show name">
              </label>
              <label class="field" style="display:flex; align-items:center; gap:10px; margin-top:8px;">
                <input type="checkbox" id="podcastFeedAutoDownload">
                <span>AUTO-DOWNLOAD NEW EPISODES AS THEY APPEAR</span>
              </label>
              <div class="actions">
                <button class="btn primary" id="podcastFeedAdd">+ ADD FEED</button>
              </div>
            </div>
          </div>

          <div class="continue-row">
            <button class="btn ghost" id="librariesContinue" disabled>CONTINUE TO SCAN &rarr;</button>
          </div>
        </div>
      `,h(``).catch(e=>c(e.message)),_(),p(),document.getElementById(`libraryName`).addEventListener(`input`,e=>{e.target.dataset.touched=`1`}),document.getElementById(`podcastFeedAdd`).addEventListener(`click`,async()=>{let e=document.getElementById(`podcastFeedURL`).value.trim(),t=document.getElementById(`podcastFeedTitle`).value.trim(),n=document.getElementById(`podcastFeedAutoDownload`).checked;if(c(``),!e)return c(`paste a podcast feed url first`);let r=document.getElementById(`podcastFeedAdd`);r.disabled=!0;let i=r.textContent;r.textContent=`ADDING…`;try{await s(`/api/v1/podcasts/feeds`,{method:`POST`,body:JSON.stringify({url:e,title:t,autoDownloadEnabled:n})}),document.getElementById(`podcastFeedURL`).value=``,document.getElementById(`podcastFeedTitle`).value=``,await p()}catch(e){c(e.message)}finally{r.disabled=!1,r.textContent=i}}),document.getElementById(`libraryAdd`).addEventListener(`click`,async()=>{let e=document.getElementById(`libraryPath`).value.trim(),t=document.getElementById(`libraryName`).value.trim(),n=document.getElementById(`libraryKind`).value;if(c(``),!e)return c(`pick a folder first — browse above or paste a path`);let r=document.getElementById(`libraryAdd`);r.disabled=!0;let i=r.textContent;r.textContent=`ATTACHING…`;try{await s(`/api/v1/setup/libraries`,{method:`POST`,body:JSON.stringify({path:e,name:t,kind:n})}),document.getElementById(`libraryPath`).value=``;let r=document.getElementById(`libraryName`);r.value=``,delete r.dataset.touched,await _()}catch(e){c(e.message)}finally{r.disabled=!1,r.textContent=i}}),document.getElementById(`librariesContinue`).addEventListener(`click`,async()=>{d.length===0?c(`attach at least one folder first`):await o()})}function b(){r.innerHTML=`
        <div class="card-head"><span class="caret">&gt;</span> INDEX YOUR MEDIA</div>
        <h2>One last thing — let's build the catalog.</h2>
        <p class="lede">samo reads each file once to learn what it has. Large libraries take a few minutes. You can skip and come back to this later from settings.</p>
        <div class="actions">
          <button class="btn primary" id="scanRun">RUN INITIAL SCAN</button>
          <button class="btn ghost" id="finishLater">SKIP FOR NOW</button>
        </div>
        <div id="scanOutput" style="margin-top: 18px;"></div>
      `,document.getElementById(`scanRun`).addEventListener(`click`,async()=>{let e=document.getElementById(`scanRun`);e.disabled=!0;let t=e.textContent;e.textContent=`SCANNING…`;let n=document.getElementById(`scanOutput`);n.innerHTML=`<div class="scan-output">// kicking off scan…</div>`,c(``);let r=``;try{let e=await s(`/api/v1/setup/scan`,{method:`POST`});if(r=e&&e.job&&e.job.id,!r)throw Error(`scan job not returned`)}catch(r){n.innerHTML=``,c(r.message),e.disabled=!1,e.textContent=t;return}let i=async()=>{let a;try{a=await s(`/api/v1/scan/jobs/`+encodeURIComponent(r),{method:`GET`})}catch(r){n.innerHTML=``,c(r.message),e.disabled=!1,e.textContent=t;return}if(a.status===`running`||a.status===`pending`)n.innerHTML=`<div class="scan-output">// indexing… `+(a.filesSeen||0)+` files seen</div>`,setTimeout(i,1200);else{if(a.status===`completed`){let e=[(a.filesSeen||0)+` files`];a.itemsPruned&&e.push(a.itemsPruned+` items pruned`),n.innerHTML=`<div class="scan-output success">// scan complete · `+e.join(` · `)+`</div>`,await o()}else n.innerHTML=`<div class="scan-output" style="color: var(--danger); border-color: var(--danger);">// scan failed: `+l(a.error||`unknown error`)+`</div>`;e.disabled=!1,e.textContent=t}};setTimeout(i,600)}),document.getElementById(`finishLater`).addEventListener(`click`,async()=>{try{await s(`/api/v1/setup/complete`,{method:`POST`})}catch(e){c(e.message);return}window.location.href=`/`})}function x(){r.innerHTML=`
        <div class="card-head"><span class="caret">&gt;</span> READY</div>
        <h2 class="keep-case">samo is live.</h2>
        <p class="lede">Catalog seeded. Your token is stored in this browser — clear site data to sign out. Open the dashboard to start listening.</p>
        <div class="actions">
          <a class="btn primary" href="/">OPEN DASHBOARD &rarr;</a>
        </div>
      `}function S(){if(n)switch(n.currentStep){case`admin`:u();break;case`libraries`:y();break;case`scan`:b();break;default:x()}}o().catch(e=>{r.innerHTML=`<div class="card-head"><span class="caret">&gt;</span> ERROR</div><h2>Setup unavailable</h2><p class="lede">`+l(e.message)+`</p>`})})();
//# sourceMappingURL=setup-DUca3Bca.js.map