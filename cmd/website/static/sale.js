// Buy QWD (SALE-8): the buyer pays from their OWN Ethereum wallet (injected
// provider, e.g. MetaMask) into the QwidSale contract. The website only tells
// this page where the contract is and, when the KYC gate is on, signs a
// voucher for the logged-in user's own QWID address. Every DOM write here uses
// textContent / createElement - never innerHTML.
(function () {
    const SALE_ABI = [
        'function quoteETH(uint256 weiAmount) view returns (uint64)',
        'function quoteUSDC(uint256 usdcAmount) view returns (uint64)',
        'function priceUsd() view returns (uint256)',
        'function REFUND_TIMEOUT() view returns (uint256)',
        'function buyWithETH(bytes20 qwid, uint64 minQwd, bytes voucher) payable returns (uint256 id)',
        'function buyWithUSDC(bytes20 qwid, uint256 usdcAmount, uint64 minQwd, bytes voucher) returns (uint256 id)',
        'function purchases(uint256 id) view returns (tuple(address buyer, bytes20 qwid, uint8 asset, uint256 amountPaid, uint64 qwdAmount, uint64 createdAt, uint8 status))',
        'function refund(uint256 id)',
        'event Purchased(uint256 indexed id, address indexed buyer, bytes20 qwid, uint8 asset, uint256 amountPaid, uint64 qwdAmount)',
        'event Accepted(uint256 indexed id)',
        'event Confirmed(uint256 indexed id, bytes32 qwidTxHash)',
        'event Refunded(uint256 indexed id, address indexed by)',
        'error ZeroQwidAddress()', 'error StaleFeed()', 'error BadFeedAnswer()',
        'error OutsideLimits(uint256 usd)', 'error Slippage(uint64 qwd, uint64 minQwd)',
        'error SoldOut(uint64 qwd, uint64 remaining)', 'error ZeroQwd()', 'error BadStatus(uint8 status)',
        'error TooLate()', 'error TooEarly()', 'error NotBuyer()', 'error TransferFailed()',
        'error VoucherRequired()', 'error BadVoucher()', 'error VoucherExpired()', 'error VoucherUsed()',
        'error VoucherAmount()', 'error CapExceeded(uint256 bought, uint256 cap)', 'error EnforcedPause()',
        // Owner/deploy-time only (final review I3/I4); listed so a revert still decodes by name.
        'error BadFeedDecimals(uint8 decimals)', 'error RemainingTooLarge(uint64 remaining)'
    ];
    const ERC20_ABI = [
        'function allowance(address owner, address spender) view returns (uint256)',
        'function approve(address spender, uint256 amount) returns (bool)'
    ];
    const STATUS = ['None', 'Pending', 'Accepted', 'Confirmed', 'Refunded'];
    const ERROR_TEXT = {
        StaleFeed: 'The ETH price feed is stale - try again later or pay with USDC.',
        BadFeedAnswer: 'The ETH price feed is unavailable - try again later or pay with USDC.',
        OutsideLimits: 'The amount is outside the purchase limits of the sale.',
        Slippage: 'The price moved by more than 1% - get a new quote and try again.',
        SoldOut: 'Not enough QWD left on offer for this amount.',
        ZeroQwd: 'The amount is too small.',
        TooEarly: 'A purchase can be refunded only 24 hours after it was made.',
        TooLate: 'Too late.',
        NotBuyer: 'Only the wallet that paid can refund this purchase.',
        BadStatus: 'The purchase is no longer pending.',
        VoucherRequired: 'The sale requires KYC approval.',
        BadVoucher: 'The KYC voucher does not match this wallet - request a new one.',
        VoucherExpired: 'The KYC voucher expired - try again.',
        VoucherUsed: 'The KYC voucher was already used - try again.',
        VoucherAmount: 'The purchase is larger than the KYC voucher allows - try again.',
        CapExceeded: 'This wallet reached its purchase cap.',
        EnforcedPause: 'The sale is paused.'
    };
    const POLL_MS = 15000;

    let cfg = null;          // /api/sale/config
    let account = null;      // connected Ethereum address
    let pollTimer = null;
    let refundTimeout = 24n * 3600n;

    const $ = (id) => document.getElementById(id);

    function setSaleAlert(text, isError) {
        const el = $('sale-alert');
        el.textContent = '';
        if (!text) return;
        const div = document.createElement('div');
        div.className = 'alert ' + (isError ? 'alert-error' : 'alert-success');
        div.textContent = text;
        el.appendChild(div);
    }

    function errorText(e) {
        if (e && e.revert && e.revert.name) return ERROR_TEXT[e.revert.name] || ('The sale refused: ' + e.revert.name);
        if (e && (e.code === 'ACTION_REJECTED' || (e.info && e.info.error && e.info.error.code === 4001))) return 'Cancelled in your wallet.';
        return (e && (e.shortMessage || e.message)) || String(e);
    }

    function fmtQwd(base) {
        return ethers.formatUnits(base, 8) + ' QWD';
    }

    // The purchase list is per session QWID address (and chain/contract), so
    // one user of this browser never sees another user's purchases.
    function storageKey(c) {
        return 'qwidSale:' + c.chainId + ':' + c.contract.toLowerCase() + ':' + c.qwidAddress;
    }

    function storedIds(c) {
        try {
            const v = JSON.parse(localStorage.getItem(storageKey(c)) || '[]');
            return Array.isArray(v) ? v.filter((x) => /^[0-9]+$/.test(String(x))).map(String) : [];
        } catch (e) {
            return [];
        }
    }

    function rememberId(c, id) {
        const ids = storedIds(c);
        if (!ids.includes(id)) ids.push(id);
        localStorage.setItem(storageKey(c), JSON.stringify(ids));
    }

    // loadConfig asks the server again, every time: the logged-in user can
    // change without a page reload (logout, another login), and the config
    // carries the QWID address the QWD go to. On failure nothing stale stays.
    async function loadConfig() {
        let res, data;
        try {
            res = await fetch('/api/sale/config');
            data = await res.json();
        } catch (e) {
            res = null;
        }
        if (!res || !res.ok) {
            cfg = null;
            $('sale-qwid').textContent = '-';
            $('sale-gate').textContent = '';
            $('sale-purchases').textContent = '';
            throw new Error((data && data.error) || 'The QWD sale is not available');
        }
        cfg = data;
        $('sale-qwid').textContent = cfg.qwidAddress;
        $('sale-gate').textContent = cfg.gateOn
            ? 'This sale requires KYC approval of your account.'
            : '';
        return cfg;
    }

    function injected() {
        if (!window.ethereum) throw new Error('No Ethereum wallet found - install a browser wallet such as MetaMask.');
        return window.ethereum;
    }

    async function ensureChain() {
        const eth = injected();
        const want = '0x' + Number(cfg.chainId).toString(16);
        const have = await eth.request({ method: 'eth_chainId' });
        if (String(have).toLowerCase() === want) return;
        try {
            await eth.request({ method: 'wallet_switchEthereumChain', params: [{ chainId: want }] });
        } catch (e) {
            if (e && e.code === 4902) throw new Error('Add the network with chain id ' + cfg.chainId + ' to your wallet first.');
            throw e;
        }
    }

    // A fresh provider after any network switch (ethers refuses a provider whose network changed).
    function provider() {
        return new ethers.BrowserProvider(injected());
    }

    function saleContract(runner) {
        return new ethers.Contract(cfg.contract, SALE_ABI, runner);
    }

    async function connect() {
        setSaleAlert('');
        try {
            await loadConfig();
            const accounts = await injected().request({ method: 'eth_requestAccounts' });
            await ensureChain();
            account = ethers.getAddress(accounts[0]);
            $('sale-account').textContent = 'Connected: ' + account;
            try { refundTimeout = await saleContract(provider()).REFUND_TIMEOUT(); } catch (e) { /* keep 24 h */ }
            refreshAll();
        } catch (e) {
            setSaleAlert(errorText(e), true);
        }
    }

    function readAmount() {
        const asset = $('sale-asset').value;
        const raw = $('sale-amount').value.trim();
        if (!raw) throw new Error('Enter an amount');
        const amount = asset === 'USDC' ? ethers.parseUnits(raw, 6) : ethers.parseEther(raw);
        if (amount <= 0n) throw new Error('Enter a positive amount');
        return { asset, amount };
    }

    async function quote() {
        if (!account) throw new Error('Connect your wallet first');
        await ensureChain();
        const { asset, amount } = readAmount();
        const sale = saleContract(provider());
        const qwd = asset === 'USDC' ? await sale.quoteUSDC(amount) : await sale.quoteETH(amount);
        $('sale-quote').textContent = 'You receive about ' + fmtQwd(qwd) + ' (at least ' + fmtQwd(qwd * 99n / 100n) + ').';
        return { asset, amount, qwd, sale };
    }

    async function onQuote() {
        setSaleAlert('');
        try { await quote(); } catch (e) { setSaleAlert(errorText(e), true); }
    }

    // maxUsd for the voucher (8 decimals): exact for USDC; for ETH the USD
    // value implied by the quote, plus 2% for the ETH price moving meanwhile.
    async function voucherMaxUsd(asset, amount, qwd, sale) {
        if (asset === 'USDC') return amount * 100n;
        const price = await sale.priceUsd();
        const usd = ((qwd + 1n) * price + 99999999n) / 100000000n;
        return usd * 102n / 100n + 1n;
    }

    async function requestVoucher(maxUsd) {
        const res = await fetch('/api/sale/voucher', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ buyer: account, maxUsd: maxUsd.toString() })
        });
        const data = await res.json();
        if (!res.ok) throw new Error(data.error || 'Could not get a KYC voucher');
        return data.voucher;
    }

    async function buy() {
        setSaleAlert('');
        const btn = $('sale-buy');
        btn.disabled = true;
        try {
            // The address the buyer sees is the one QWD must go to: reload the
            // config and refuse if the session's address is not that one.
            const shown = $('sale-qwid').textContent;
            const c = await loadConfig();
            if (c.qwidAddress !== shown) {
                refreshAll();
                throw new Error('You are now logged in as a different user: QWD would go to ' + c.qwidAddress +
                    ', not ' + shown + '. Check the address above and press Buy again.');
            }
            const { asset, amount, qwd, sale } = await quote();
            const minQwd = qwd * 99n / 100n;
            const voucher = c.gateOn ? await requestVoucher(await voucherMaxUsd(asset, amount, qwd, sale)) : '0x';
            const signer = await provider().getSigner();
            const saleW = new ethers.Contract(c.contract, SALE_ABI, signer);
            const qwid = '0x' + c.qwidAddress;
            let tx;
            if (asset === 'USDC') {
                const usdc = new ethers.Contract(c.usdc, ERC20_ABI, signer);
                const allowance = await usdc.allowance(account, c.contract);
                if (allowance < amount) {
                    setSaleAlert('Approve the USDC payment in your wallet...', false);
                    await (await usdc.approve(c.contract, amount)).wait();
                }
                setSaleAlert('Confirm the purchase in your wallet...', false);
                tx = await saleW.buyWithUSDC(qwid, amount, minQwd, voucher);
            } else {
                setSaleAlert('Confirm the purchase in your wallet...', false);
                tx = await saleW.buyWithETH(qwid, minQwd, voucher, { value: amount });
            }
            setSaleAlert('Waiting for the Ethereum transaction ' + tx.hash + '...', false);
            const receipt = await tx.wait();
            let id = null;
            for (const log of receipt.logs) {
                if (log.address.toLowerCase() !== c.contract.toLowerCase()) continue;
                try {
                    const ev = saleW.interface.parseLog(log);
                    if (ev && ev.name === 'Purchased') id = ev.args.id.toString();
                } catch (e) { /* another event */ }
            }
            if (id === null) throw new Error('Purchase sent (' + tx.hash + ') but its id was not found - check the status by id below.');
            rememberId(c, id);
            setSaleAlert('Purchase #' + id + ' is pending. QWD arrive about 2 hours after the Foundation accepts it.', false);
            refreshAll();
        } catch (e) {
            setSaleAlert(errorText(e), true);
        } finally {
            btn.disabled = false;
        }
    }

    async function refund(id) {
        setSaleAlert('');
        try {
            await ensureChain();
            const signer = await provider().getSigner();
            const tx = await saleContract(signer).refund(id);
            setSaleAlert('Refunding purchase #' + id + '...', false);
            await tx.wait();
            setSaleAlert('Purchase #' + id + ' refunded.', false);
            refreshAll();
        } catch (e) {
            setSaleAlert(errorText(e), true);
        }
    }

    function showQwidTx(hash) {
        showTab('explorer');
        $('explorer-query').value = hash;
        searchExplorer();
    }

    function line(parent, text, cls) {
        const d = document.createElement('div');
        if (cls) d.className = cls;
        d.textContent = text;
        parent.appendChild(d);
        return d;
    }

    async function renderPurchase(id, row) {
        const sale = saleContract(provider());
        const p = await sale.purchases(id);
        row.textContent = '';
        const status = Number(p.status);
        if (status === 0) {
            line(row, 'Purchase #' + id + ': not found');
            return;
        }
        const paid = Number(p.asset) === 1 ? ethers.formatUnits(p.amountPaid, 6) + ' USDC' : ethers.formatEther(p.amountPaid) + ' ETH';
        line(row, 'Purchase #' + id + ': ' + STATUS[status] + ' - ' + fmtQwd(p.qwdAmount) + ' for ' + paid, 'stat-value');
        line(row, 'QWID address: ' + ethers.hexlify(p.qwid).slice(2), 'stat-label');
        if (status === 1) {
            const refundAt = BigInt(p.createdAt) + refundTimeout;
            const now = BigInt(Math.floor(Date.now() / 1000));
            if (now >= refundAt) {
                line(row, 'Not accepted within 24 hours - you can take your payment back.');
                if (account && account.toLowerCase() === p.buyer.toLowerCase()) {
                    const b = document.createElement('button');
                    b.className = 'btn-danger';
                    b.textContent = 'Refund';
                    b.addEventListener('click', () => refund(id));
                    row.appendChild(b);
                } else {
                    line(row, 'Connect the wallet that paid (' + p.buyer + ') to refund.');
                }
            } else {
                line(row, 'Waiting for the Foundation to accept. Refundable from ' + new Date(Number(refundAt) * 1000).toLocaleString() + ' if not accepted.');
            }
        } else if (status === 2) {
            line(row, 'Accepted: QWD arrive about 2 hours after acceptance.');
        } else if (status === 3) {
            // A log query from block 0: many public RPCs refuse such a range.
            // Without it, show the status without the transaction link.
            let evs = [];
            try {
                evs = await sale.queryFilter(sale.filters.Confirmed(id), 0, 'latest');
            } catch (e) {
                evs = [];
            }
            if (evs.length > 0) {
                const hash = evs[evs.length - 1].args.qwidTxHash.slice(2);
                const a = document.createElement('a');
                a.href = '#';
                a.textContent = 'QWID transaction ' + hash;
                a.addEventListener('click', (e) => { e.preventDefault(); showQwidTx(hash); });
                row.appendChild(a);
            } else {
                line(row, 'Delivered on the QWID chain.');
            }
        } else if (status === 4) {
            line(row, 'Refunded: the payment was returned to ' + p.buyer + '.');
        }
    }

    async function refreshAll() {
        const list = $('sale-purchases');
        try {
            await loadConfig();
        } catch (e) {
            return;
        }
        const ids = storedIds(cfg);
        list.textContent = '';
        if (ids.length === 0) {
            line(list, 'No purchases from this browser yet.', 'stat-label');
            return;
        }
        if (!window.ethereum) {
            line(list, 'Connect your Ethereum wallet to see the status of your purchases.', 'stat-label');
            return;
        }
        try {
            const have = await window.ethereum.request({ method: 'eth_chainId' });
            if (BigInt(have) !== BigInt(cfg.chainId)) {
                line(list, 'Switch your wallet to chain ' + cfg.chainId + ' (Connect wallet) to see the status of your purchases.', 'stat-label');
                return;
            }
        } catch (e) {
            line(list, errorText(e), 'stat-label');
            return;
        }
        for (const id of ids.slice().reverse()) {
            const row = document.createElement('div');
            row.className = 'stat-item';
            list.appendChild(row);
            try { await renderPurchase(id, row); } catch (e) { row.textContent = 'Purchase #' + id + ': ' + errorText(e); }
        }
    }

    async function track() {
        setSaleAlert('');
        const v = $('sale-track-id').value.trim();
        if (!/^[1-9][0-9]*$/.test(v)) { setSaleAlert('Enter a purchase id', true); return; }
        let c;
        try { c = await loadConfig(); } catch (e) { setSaleAlert(e.message, true); return; }
        rememberId(c, v);
        $('sale-track-id').value = '';
        refreshAll();
    }

    async function open() {
        setSaleAlert('');
        try {
            await loadConfig();
        } catch (e) {
            setSaleAlert(e.message, true);
            return;
        }
        refreshAll(); // reloads the config itself, like every poll
        if (pollTimer) clearInterval(pollTimer);
        pollTimer = setInterval(() => {
            if ($('panel-buy').classList.contains('active')) refreshAll();
            else { clearInterval(pollTimer); pollTimer = null; }
        }, POLL_MS);
    }

    // The Buy QWD tab: the page's showTab() does not know it, so switch here.
    // showTab() of any other tab deactivates every .tab and .panel, this one included.
    $('tab-buy').addEventListener('click', () => {
        document.querySelectorAll('.panel').forEach((p) => p.classList.remove('active'));
        document.querySelectorAll('.tab').forEach((t) => t.classList.remove('active'));
        $('panel-buy').classList.add('active');
        $('tab-buy').classList.add('active');
        open();
    });

    const ACTIONS = { connect: connect, quote: onQuote, buy: buy, track: track };
    document.addEventListener('click', (e) => {
        const el = e.target.closest('[data-sale]');
        if (!el) return;
        const fn = ACTIONS[el.dataset.sale];
        if (fn) fn();
    });
    if (window.ethereum && window.ethereum.on) {
        window.ethereum.on('accountsChanged', (accs) => {
            account = accs && accs[0] ? ethers.getAddress(accs[0]) : null;
            $('sale-account').textContent = account ? 'Connected: ' + account : '';
            refreshAll();
        });
        window.ethereum.on('chainChanged', () => refreshAll());
    }

    window.QwidSale = { open: open };
})();
