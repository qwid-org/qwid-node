// Package genesis maintains access to the genesis file.
package genesis

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/wallet"
	"math"
	"os"
	"strings"
)

type GenesisStaking struct {
	Account            string `json:"account"`
	Amount             int64  `json:"amount"`
	LockedAmount       int64  `json:"locked_amount"`
	ReleasedPerBlock   int64  `json:"released_per_block"`
	DelegatedAccount   int16  `json:"delegated_account"`
	OperationalAccount bool   `json:"operational_account"`
	PubKey             string `json:"pub_key"`
	PubKey2            string `json:"pub_key_2,omitempty"`
}

type GenesisTransactions struct {
	Account                 string `json:"account"`
	Amount                  int64  `json:"amount"`
	LockedAmount            int64  `json:"locked_amount"`
	ReleasedPerBlock        int64  `json:"released_per_block"`
	DelegatedAccount        int16  `json:"delegated_account"`
	PubKey                  string `json:"pub_key"`
	Signature               string `json:"signature"`
	EscrowTransactionsDelay int64  `json:"escrow_transactions_delay"`
	MultiSignNumber         uint8  `json:"multi_sign_number"`
	MultiSignAddresses      string `json:"multi_sign_addresses"`
}

// Genesis represents the genesis file.
type Genesis struct {
	Timestamp               int64                 `json:"date"`
	ChainID                 int16                 `json:"chain_id"`   // The chain id represents an unique id for this running instance.
	Difficulty              int32                 `json:"difficulty"` // How difficult it needs to be to solve the work problem.
	RewardRatio             float64               `json:"reward_ratio"`
	BlockTimeInterval       float32               `json:"block_time_interval"`
	MaxTotalSupply          int64                 `json:"max_total_supply"`
	InitSupply              int64                 `json:"init_supply"`
	DifficultyMultiplier    int32                 `json:"difficulty_multiplier"`
	DifficultyChange        float32               `json:"difficulty_change"`
	MaxGasUsage             int64                 `json:"max_gas_usage"`
	MaxGasPrice             int64                 `json:"max_gas_price"`
	MaxTransactionsPerBlock int16                 `json:"max_transactions_per_block"`
	MaxTransactionInPool    int                   `json:"max_transaction_in_pool"`
	MaxPeersConnected       int                   `json:"max_peers_connected"`
	NumberOfHashesInBucket  int64                 `json:"number_of_hashes_in_bucket"`
	NumberOfBlocksInBucket  int64                 `json:"number_of_blocks_in_bucket"`
	MinStakingForNode       int64                 `json:"min_staking_for_node"`
	MinStakingUser          int64                 `json:"min_staking_user"`
	OraclesHeightDistance   int64                 `json:"oracles_height_distance"`
	VotingHeightDistance    int64                 `json:"voting_height_distance"`
	StakedBalances          []GenesisStaking      `json:"staked_balances"`
	Transactions            []GenesisTransactions `json:"transactions"`
	Signature               string                `json:"signature"`
	OperatorPubKey          string                `json:"operator_pub_key"`
	// The operator's secondary key, registered under the operator identity.
	// Optional (omitempty keeps the digest of configs without it unchanged),
	// but the dual-key rule lets an identity send nothing but key
	// registrations until it holds both keys, so without it - or a pub_key_2
	// on the operator's own staking entry - the operator's first act must be
	// registering its spare.
	OperatorPubKey2              string `json:"operator_pub_key_2,omitempty"`
	MaxTransactionDelay          int64  `json:"max_transaction_delay"`
	MaxTransactionInMultiSigPool int64  `json:"max_transaction_in_multi_sig_pool"`
	MessageInitialization        []byte `json:"message_initialization"`
	MaxMessageSizeBytes          int32  `json:"max_message_size_bytes"`
	// Attestations (docs/SPEC_attestation_difficulty.md). Optional:
	// omitempty keeps the digest of a genesis without them unchanged, and an
	// absent attestation_slots leaves attestations off.
	AttestationSlots            int64 `json:"attestation_slots,omitempty"`
	AttestationProducerPerMille int64 `json:"attestation_producer_per_mille,omitempty"`
	AttestationBonusDenominator int64 `json:"attestation_bonus_denominator,omitempty"`
	MinStakingForAttester       int64 `json:"min_staking_for_attester,omitempty"`
}

// GenesisConfigDigest hashes the whole genesis configuration - consensus
// parameters, staking allocation, genesis transactions - except the header
// signature, which signs over this digest (S9-01). It is stored as the
// genesis block's StateRoot, so it enters the genesis BlockHash that peers
// compare in the hi handshake (GB): a node started from a different
// genesis.json has a different chain identity and is refused, instead of
// syncing and then forking on the first block the two configs judge apart.
// Genesis has no parent state to commit to, so the field is free at height 0
// (VerifyStateRoot skips it).
func GenesisConfigDigest(g Genesis) (common.Hash, error) {
	g.Signature = ""
	b, err := json.Marshal(g)
	if err != nil {
		return common.Hash{}, err
	}
	h, err := common.CalcHashToByte(b)
	if err != nil {
		return common.Hash{}, err
	}
	return common.GetHashFromBytes(h), nil
}

func storeGenesisPubKey(pubkeystr string, primary bool) common.PubKey {
	pubKeyOpBytes, err := hex.DecodeString(pubkeystr)
	if err != nil {
		// Naming the field and the expected encoding matters: the wallet file
		// stores this key as base64 (PubKey.ByteValue is a []byte, which
		// encoding/json base64-encodes), so pasting it straight from there
		// lands here. The old message said "cannot decode address", which sent
		// operators looking at the account field instead of the key.
		logger.GetLogger().Fatalf("cannot decode pub_key in genesis config: expected hex, got %d characters that are not hex (%v). "+
			"Start the mining node to print this wallet's keys in hex.", len(pubkeystr), err)
	}
	addressOp1, err := common.PubKeyToAddress(pubKeyOpBytes[:], primary)
	if err != nil {
		logger.GetLogger().Fatalf("cannot retrieve operator address from pub key in genesis block %v", err)
	}
	pubKeyOp1 := common.PubKey{}
	err = pubKeyOp1.Init(pubKeyOpBytes, addressOp1)
	if err != nil {
		logger.GetLogger().Fatalf("cannot initialize operator pub key in genesis block %v", err)
	}
	err = blocks.StorePubKey(pubKeyOp1)
	if err != nil {
		logger.GetLogger().Fatal("cannot store genesis operator pubkey", err)
	}
	err = blocks.StorePubKeyInPatriciaTrie(pubKeyOp1)
	if err != nil {
		logger.GetLogger().Fatal("cannot store genesis pubkey in patricia trie", err)
	}
	return pubKeyOp1
}

// storeGenesisSecondaryKey registers a secondary key under owner's identity,
// exactly as a block does for a registration authorised by owner's primary
// key: the key record names owner, and its derived address joins owner's list.
//
// storeGenesisPubKey must not be used for this. It names the key's OWN derived
// address as its identity, which for a spare opens a separate identity nobody
// owns and leaves owner's list pointing at a record that names somebody else.
func storeGenesisSecondaryKey(pubkeystr string, owner common.Address) (common.PubKey, error) {
	b, err := hex.DecodeString(pubkeystr)
	if err != nil {
		return common.PubKey{}, fmt.Errorf("cannot decode secondary pub key in genesis config: expected hex: %w", err)
	}
	if !common.IsValidPubKeyLength(len(b), false) {
		return common.PubKey{}, fmt.Errorf("secondary pub key in genesis config is %d bytes, which matches no secondary scheme", len(b))
	}
	pk := common.PubKey{}
	if err := pk.Init(b, owner); err != nil {
		return common.PubKey{}, err
	}
	pk.Primary = false
	if pk.Address, err = common.PubKeyToAddress(b, false); err != nil {
		return common.PubKey{}, err
	}
	pk.MainAddress = owner
	if err := blocks.StorePubKey(pk); err != nil {
		return common.PubKey{}, err
	}
	if err := blocks.StorePubKeyInPatriciaTrie(pk); err != nil {
		return common.PubKey{}, err
	}
	return pk, nil
}

func CreateBlockFromGenesis(genesis Genesis) blocks.Block {
	//myWallet := wallet.GetActiveWallet()
	//logger.GetLogger().Println(myWallet.PublicKey.GetHex())
	initSupplyWithoutStaked := common.InitSupply
	for _, balance := range genesis.StakedBalances {
		initSupplyWithoutStaked -= balance.Amount
	}
	pkOp1 := storeGenesisPubKey(genesis.OperatorPubKey, true)
	addressOp1 := pkOp1.Address
	if genesis.OperatorPubKey2 != "" {
		if _, err := storeGenesisSecondaryKey(genesis.OperatorPubKey2, addressOp1); err != nil {
			logger.GetLogger().Fatalf("cannot register operator_pub_key_2: %v", err)
		}
	}
	accDel1 := account.Accounts.AllAccounts[addressOp1.ByteValue]
	accDel1.Balance = initSupplyWithoutStaked
	accDel1.Address = addressOp1.ByteValue
	account.Accounts.AllAccounts[addressOp1.ByteValue] = accDel1

	walletNonce := int64(0)
	blockTransactionsHashesBytes := [][]byte{}
	blockTransactionsHashes := []common.Hash{}
	genesisTxs := []transactionsDefinition.Transaction{}
	for _, genTx := range genesis.Transactions {
		ab, err := hex.DecodeString(genTx.Account)
		if err != nil {
			logger.GetLogger().Fatal("cannot decode address from string in genesis block")
		}
		a, err := common.BytesToAddress(ab)
		if err != nil {
			logger.GetLogger().Fatal("cannot decode address from bytes in genesis block")
		}

		tx := GenesisTransaction(addressOp1, a, genTx, walletNonce, genesis.Timestamp)
		err = tx.CalcHashAndSet()
		if err != nil {
			logger.GetLogger().Fatalf("cannot calculate hash of transaction in genesis block %v", err)
		}
		err = tx.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:])
		if err != nil {
			logger.GetLogger().Fatalf("cannot store transaction of genesis block %v", err)
		}
		genesisTxs = append(genesisTxs, tx)
		blockTransactionsHashesBytes = append(blockTransactionsHashesBytes, tx.GetHash().GetBytes())
		blockTransactionsHashes = append(blockTransactionsHashes, tx.GetHash())
		walletNonce++
	}
	for _, stkTx := range genesis.StakedBalances {

		ab, err := hex.DecodeString(stkTx.Account)
		if err != nil {
			logger.GetLogger().Fatal("cannot decode address from string in genesis block")
		}
		addrb := [common.AddressLength]byte{}
		copy(addrb[:], ab)
		delAddrb := [common.AddressLength]byte{}
		firstDel := common.GetDelegatedAccountAddress(stkTx.DelegatedAccount)
		copy(delAddrb[:], firstDel.GetBytes())
		sd := account.StakingDetail{
			Amount:      stkTx.Amount,
			Reward:      0,
			LastUpdated: genesis.Timestamp,
		}
		sds := map[int64][]account.StakingDetail{}
		sds[0] = []account.StakingDetail{sd}
		as := account.StakingAccount{
			StakedBalance:      stkTx.Amount,
			StakingRewards:     0,
			DelegatedAccount:   delAddrb,
			Address:            addrb,
			OperationalAccount: stkTx.OperationalAccount,
			OperationalSince:   genesis.Timestamp,
			LockedInitBlock:    []int64{0},
			LockedAmount:       []int64{stkTx.LockedAmount},
			ReleasePerBlock:    []int64{stkTx.ReleasedPerBlock},
			StakingDetails:     sds,
		}
		pk1 := storeGenesisPubKey(stkTx.PubKey, true)
		if stkTx.PubKey2 != "" {
			if _, err := storeGenesisSecondaryKey(stkTx.PubKey2, pk1.Address); err != nil {
				logger.GetLogger().Fatalf("cannot register pub_key_2 of staking account %s: %v", stkTx.Account, err)
			}
		}
		if err != nil {
			logger.GetLogger().Fatal("cannot decode pubkey from string in genesis block")
		}
		account.StakingAccounts[stkTx.DelegatedAccount].AllStakingAccounts[addrb] = as
		account.StakingAccounts[stkTx.DelegatedAccount].StakeChangedAt = genesis.Timestamp
	}
	err := account.StoreStakingAccounts(0)
	if err != nil {
		logger.GetLogger().Fatalln("cannot store staking accounts")
	}
	genesisMerkleTrie, err := transactionsPool.BuildMerkleTree(0, blockTransactionsHashesBytes, transactionsPool.GlobalMerkleTree.DB)
	if err != nil {
		logger.GetLogger().Fatalf("cannot generate genesis merkleTrie %v", err)
	}
	defer genesisMerkleTrie.Destroy()

	err = genesisMerkleTrie.StoreTree(0)
	if err != nil {
		logger.GetLogger().Fatalf("cannot store genesis merkleTrie %v", err)
	}
	rootHash := common.Hash{}
	rootHash.Set(genesisMerkleTrie.GetRootHash())

	enc1, err := oqs.GenerateBytesFromParams(common.SigName(), common.PubKeyLength(false), common.PrivateKeyLength(), common.SignatureLength(false), common.IsPaused())
	if err != nil {
		logger.GetLogger().Fatalf("connot generate encryption bytes %v", err)
	}
	enc2, err := oqs.GenerateBytesFromParams(common.SigName2(), common.PubKeyLength2(false), common.PrivateKeyLength2(), common.SignatureLength2(false), common.IsPaused2())
	if err != nil {
		logger.GetLogger().Fatalf("connot generate encryption bytes %v", err)
	}
	// The header signature covers the body through BodyHash (S3-04), so the
	// body is fixed first. StateRoot carries the config digest (S9-01).
	bb := blocks.BaseBlock{
		BlockTimeStamp:   genesis.Timestamp,
		RewardPercentage: 0,
		Supply:           common.InitSupply + account.GetReward(common.InitSupply),
	}
	bodyHash, err := bb.CalcBodyHash()
	if err != nil {
		logger.GetLogger().Fatalf("cannot calculate hash of genesis block body %v", err)
	}
	configDigest, err := GenesisConfigDigest(genesis)
	if err != nil {
		logger.GetLogger().Fatalf("cannot hash genesis config %v", err)
	}
	bh := blocks.BaseHeader{
		PreviousHash:     common.EmptyHash(),
		Difficulty:       genesis.Difficulty,
		Height:           0,
		DelegatedAccount: common.GetDelegatedAccountAddress(1),
		OperatorAccount:  addressOp1,
		RootMerkleTree:   rootHash,
		BodyHash:         bodyHash,
		StateRoot:        configDigest,
		Encryption1:      enc1,
		Encryption2:      enc2,
		Signature:        common.Signature{},
		SignatureMessage: []byte{},
	}
	bh.SignatureMessage = bh.GetBytesWithoutSignature()

	// The header signature comes from genesis.json. A node signs nothing from
	// the config file (S9-06): only when that signature fails to verify AND
	// this node runs the operator's wallet does it print the signature the
	// file needs - the step of preparing a new genesis - and stop.
	signature, err := common.GetSignatureFromString(genesis.Signature, addressOp1)
	if err == nil {
		bh.Signature = signature
	}
	if err != nil || !bh.Verify(common.SigName(), common.SigName2(), false, false) {
		myWallet := wallet.GetActiveWallet()
		if myWallet != nil && bytes.Equal(myWallet.MainAddress.GetBytes(), addressOp1.GetBytes()) {
			// The genesis header signs the tagged message like every header
			// (stage 2A): BaseHeader.Sign, with the active (operator) wallet.
			if sign, _, serr := bh.Sign(true); serr == nil {
				logger.GetLogger().Println("Block Signature:", sign.GetHex())
			} else {
				logger.GetLogger().Println("cannot sign the genesis header:", serr)
			}
		}
		logger.GetLogger().Fatal("Block Header signature in genesis block fails to verify " +
			"(run the node with the operator wallet to print the signature genesis.json needs)")
	}

	bhHash, err := bh.CalcHash()
	if err != nil {
		logger.GetLogger().Fatalf("cannot calculate hash of genesis block header %v", err)
	}
	bb.BaseHeader = bh
	bb.BlockHeaderHash = bhHash

	bl := blocks.Block{
		BaseBlock:          bb,
		TransactionsHashes: blockTransactionsHashes,
		BlockHash:          common.EmptyHash(),
	}
	hash, err := bl.CalcBlockHash()
	if err != nil {
		logger.GetLogger().Fatalf("cannot calculate hash of genesis block %v", err)
	}
	bl.BlockHash = hash

	return bl
}

func GenesisTransaction(sender common.Address, recipient common.Address, genTx GenesisTransactions, walletNonce int64, timestamp int64) transactionsDefinition.Transaction {
	pkb, err := hex.DecodeString(genTx.PubKey)
	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	pk := common.PubKey{}
	err = pk.Init(pkb[:], recipient)
	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	err = blocks.StorePubKey(pk)
	if err != nil {
		logger.GetLogger().Fatal(err)
	}

	account.SetAccountByAddressBytes(recipient.GetBytes())

	msa := [][common.AddressLength]byte{}

	addrStr := strings.Split(genTx.MultiSignAddresses, ",")
	for _, as := range addrStr {
		if as == "" {
			continue
		}
		a, err := hex.DecodeString(as)
		if err != nil {
			logger.GetLogger().Fatal(err)
		}
		ab := [common.AddressLength]byte{}
		copy(ab[:], a[:common.AddressLength])
		msa = append(msa, ab)
	}

	txdata := transactionsDefinition.TxData{
		Recipient:                  recipient,
		Amount:                     genTx.Amount,
		OptData:                    nil,
		LockedAmount:               genTx.LockedAmount,
		ReleasePerBlock:            genTx.ReleasedPerBlock,
		DelegatedAccountForLocking: common.GetDelegatedAccountAddress(genTx.DelegatedAccount),
		EscrowTransactionsDelay:    genTx.EscrowTransactionsDelay,
		MultiSignNumber:            genTx.MultiSignNumber,
		MultiSignAddresses:         msa,
	}
	txParam := transactionsDefinition.TxParam{
		ChainID:     common.GetChainID(),
		Sender:      sender,
		SendingTime: timestamp,
		Nonce:       walletNonce,
	}
	t := transactionsDefinition.Transaction{
		TxData:    txdata,
		TxParam:   txParam,
		Hash:      common.Hash{},
		Signature: common.Signature{},
		Height:    0,
		GasPrice:  0,
		GasUsage:  0,
	}

	err = t.CalcHashAndSet()
	if err != nil {
		logger.GetLogger().Fatal("calc hash error", err)
	}

	signature, err := common.GetSignatureFromString(genTx.Signature, sender)

	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	t.Signature = signature

	if t.VerifyGenesis(common.SigName(), common.SigName2(), false, false) == false {
		// As for the header: only the operator's own node prints the
		// signature genesis.json needs (S9-06).
		myWallet := wallet.GetActiveWallet()
		if myWallet != nil && bytes.Equal(myWallet.MainAddress.GetBytes(), sender.GetBytes()) {
			// Legacy: a genesis transaction signs its bare hash, its
			// signature being part of the digest the tag comes from.
			if err := t.SignGenesisLegacy(myWallet, true); err == nil {
				logger.GetLogger().Println("Genesis transaction signature:", t.Signature.GetHex())
			}
		}
		logger.GetLogger().Fatal("genesis transaction cannot be verified " +
			"(run the node with the operator wallet to print the signature genesis.json needs)")
	}
	logger.GetLogger().Println("transaction signature: ", t.Signature.GetHex())
	return t
}

// InitGenesis sets initial values written in genesis conf file
func InitGenesis(processTransactions bool) {
	pathhome, err := os.UserHomeDir()
	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	genesis, err := Load(pathhome + "/.qwid/genesis/config/genesis.json")
	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	if !processTransactions {

		setInitParams(genesis)
	} else {
		setInitParams(genesis)
		genesisBlock := CreateBlockFromGenesis(genesis)

		merkleTrie, err := blocks.CheckBaseBlock(genesisBlock, genesisBlock, false)
		defer merkleTrie.Destroy()
		if err != nil {
			logger.GetLogger().Fatalf(err.Error())
			return
		}
		err = merkleTrie.StoreTree(0)
		if err != nil {
			logger.GetLogger().Fatalf(err.Error())
			return
		}
		hashes := genesisBlock.TransactionsHashes
		for _, h := range hashes {
			tx, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], h.GetBytes())
			if err != nil {
				logger.GetLogger().Fatalf(err.Error())
				return
			}
			err = tx.StoreToDBPoolTx(common.TransactionDBPrefix[:])
			if err != nil {
				logger.GetLogger().Fatalf(err.Error())
				return
			}

		}
		reward := account.GetReward(common.InitSupply)
		_, err = blocks.ProcessBlockTransfers(genesisBlock, reward, merkleTrie)
		if err != nil {
			logger.GetLogger().Fatalf("cannot process transactions in genesis block %v", err)
		}
		err = genesisBlock.StoreBlock()

		if err != nil {
			logger.GetLogger().Fatal(err)
		}
		err = account.StoreAccounts(0)
		if err != nil {
			logger.GetLogger().Fatal(err)
		}
		if err := blocks.CommitEVMState(genesisBlock.GetHeader().Height); err != nil {
			logger.GetLogger().Println("cannot store genesis EVM state", err)
		}
		err = account.StoreStakingAccounts(0)
		if err != nil {
			logger.GetLogger().Fatal(err)
		}
	}
}

func setInitParams(genesisConfig Genesis) {
	common.SetHeight(0)
	common.SetChainID(genesisConfig.ChainID)

	common.BlockTimeInterval = genesisConfig.BlockTimeInterval
	common.RewardRatio = genesisConfig.RewardRatio
	ratioE10, err := rewardRatioToE10(genesisConfig.RewardRatio)
	if err != nil {
		logger.GetLogger().Fatal("genesis: ", err)
	}
	common.RewardRatioPerE10 = ratioE10
	if err := validateWireParams(genesisConfig); err != nil {
		logger.GetLogger().Fatal("genesis: ", err)
	}
	if err := validateAttestationParams(genesisConfig); err != nil {
		logger.GetLogger().Fatal("genesis: ", err)
	}
	if err := validateOraclesHeightDistance(genesisConfig); err != nil {
		logger.GetLogger().Fatal("genesis: ", err)
	}
	// The network every signature is bound to, set before anything signs or
	// verifies: before the pools reload, the RPC server, sync and nonces.
	tag, err := chainTagAtStart(genesisConfig, storedGenesisDigest)
	if err != nil {
		logger.GetLogger().Fatal("genesis: ", err)
	}
	if err := common.SetChainTag(tag); err != nil {
		logger.GetLogger().Fatal("genesis: ", err)
	}
	logger.GetLogger().Printf("chain tag: %x", tag)
	applyAttestationParams(genesisConfig)
	common.BlockTimeInterval = genesisConfig.BlockTimeInterval
	common.MaxTotalSupply = genesisConfig.MaxTotalSupply
	common.InitSupply = genesisConfig.InitSupply
	common.DifficultyMultiplier = genesisConfig.DifficultyMultiplier
	common.DifficultyChange = genesisConfig.DifficultyChange
	common.MaxGasUsage = genesisConfig.MaxGasUsage
	common.MaxGasPrice = genesisConfig.MaxGasPrice
	common.MaxTransactionsPerBlock = genesisConfig.MaxTransactionsPerBlock
	common.MaxTransactionInPool = genesisConfig.MaxTransactionInPool
	common.MaxPeersConnected = genesisConfig.MaxPeersConnected
	common.NumberOfHashesInBucket = genesisConfig.NumberOfHashesInBucket
	common.NumberOfBlocksInBucket = genesisConfig.NumberOfBlocksInBucket
	common.MinStakingForNode = genesisConfig.MinStakingForNode
	common.MinStakingUser = genesisConfig.MinStakingUser
	common.OraclesHeightDistance = genesisConfig.OraclesHeightDistance
	common.VotingHeightDistance = genesisConfig.VotingHeightDistance
	common.MaxTransactionDelay = genesisConfig.MaxTransactionDelay
	common.MaxTransactionInMultiSigPool = genesisConfig.MaxTransactionInMultiSigPool
	if len(genesisConfig.MessageInitialization) == 4 { // validated above
		common.MessageInitialization = [4]byte{genesisConfig.MessageInitialization[0],
			genesisConfig.MessageInitialization[1],
			genesisConfig.MessageInitialization[2],
			genesisConfig.MessageInitialization[3]}
		common.MaxMessageSizeBytes = genesisConfig.MaxMessageSizeBytes
	}
}

// Load opens and consumes the genesis file.
func Load(path string) (Genesis, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return Genesis{}, err
	}

	var genesis Genesis
	err = json.Unmarshal(content, &genesis)
	if err != nil {
		return Genesis{}, err
	}

	mainWallet := wallet.GetActiveWallet()
	// Labelled, and through the logger. A bare address printed on its own line
	// immediately above a failure that mentions "address" is what suggested the
	// check compares addresses; it compares public keys.
	logger.GetLogger().Println("Active wallet identity:", mainWallet.MainAddress.GetHex())

	del1 := common.GetDelegatedAccountAddress(1)
	delegatedAccount := common.GetDelegatedAccount()
	// Compare bounded prefixes rather than slicing both to a fixed 100
	// characters. operator_pub_key is hand-edited text: a truncated or empty
	// one crashed the node at startup instead of reporting a bad genesis file.
	// The wallet side had the same nil-versus-empty flaw as everywhere else.
	if len(mainWallet.Account1.PublicKey.GetBytes()) > 0 &&
		common.HexPrefix(genesis.OperatorPubKey, 100) != common.HexPrefix(mainWallet.Account1.PublicKey.GetHex(), 100) &&
		delegatedAccount.GetHex() == del1.GetHex() {
		// Name the field that actually disagrees, show both sides, and say which
		// file was read. The previous wording ("Main Wallet address should be
		// the same...") described a comparison that does not happen: this
		// checks the OPERATOR PUBLIC KEY, not an address, and it printed only
		// the wallet's value, so there was nothing to compare it against and no
		// indication of which genesis file was in use — the node reads the copy
		// under ~/.qwid, which is easily not the one just edited in the repo.
		logger.GetLogger().Fatalf(
			"genesis mismatch: operator_pub_key in %s does not match this wallet's primary public key.\n"+
				"  genesis operator_pub_key: %s\n"+
				"  wallet %s primary key:    %s\n"+
				"Update operator_pub_key (and the staked pub_key / pub_key_2 entries) in that file to this "+
				"wallet's keys, or start the node with the wallet the file was built for.",
			path,
			common.HexPrefix(genesis.OperatorPubKey, 40),
			mainWallet.MainAddress.GetHex(),
			common.HexPrefix(mainWallet.Account1.PublicKey.GetHex(), 40))
	}
	return genesis, nil
}

// rewardRatioToE10 converts genesis reward_ratio to the exact integer units
// of 1e-10 that account.GetReward computes with (S9-02). A ratio that is not
// a whole number of those units is refused rather than silently rounded.
func rewardRatioToE10(r float64) (int64, error) {
	if !(r > 0 && r < 1) {
		return 0, fmt.Errorf("reward_ratio %g must be in (0, 1)", r)
	}
	scaled := r * 1e10
	n := math.Round(scaled)
	if n < 1 || math.Abs(scaled-n) > 1e-6 {
		return 0, fmt.Errorf("reward_ratio %g is not a whole multiple of 1e-10", r)
	}
	return int64(n), nil
}

// validateWireParams checks that the frame marker encodes the message size,
// as common's init() checks for the built-in defaults - which genesis then
// overwrote unchecked (S9-02). Absent fields keep the defaults.
func validateWireParams(g Genesis) error {
	if len(g.MessageInitialization) == 0 && g.MaxMessageSizeBytes == 0 {
		return nil
	}
	if len(g.MessageInitialization) != 4 {
		return fmt.Errorf("message_initialization must be 4 bytes, got %d", len(g.MessageInitialization))
	}
	if !bytes.Equal(g.MessageInitialization, common.GetByteInt32(g.MaxMessageSizeBytes)) {
		return fmt.Errorf("message_initialization %v does not encode max_message_size_bytes %d (want %v)",
			g.MessageInitialization, g.MaxMessageSizeBytes, common.GetByteInt32(g.MaxMessageSizeBytes))
	}
	return nil
}

// validateAttestationParams refuses attestation parameters the consensus code
// cannot work with. Without attestation_slots attestations are off and the
// other fields are not read.
func validateAttestationParams(g Genesis) error {
	if g.AttestationSlots == 0 {
		return nil
	}
	if g.AttestationSlots < 0 || g.AttestationSlots > 255 {
		return fmt.Errorf("attestation_slots %d must be in 1..255", g.AttestationSlots)
	}
	if g.AttestationProducerPerMille <= 0 || g.AttestationProducerPerMille > 1000 {
		return fmt.Errorf("attestation_producer_per_mille %d must be in 1..1000", g.AttestationProducerPerMille)
	}
	if g.AttestationBonusDenominator <= 0 {
		return fmt.Errorf("attestation_bonus_denominator %d must be positive", g.AttestationBonusDenominator)
	}
	if g.MinStakingForAttester <= 0 {
		return fmt.Errorf("min_staking_for_attester %d must be positive", g.MinStakingForAttester)
	}
	return nil
}

// applyAttestationParams sets the attestation parameters from the genesis.
// attestation_slots always (absent = off); the others only when present, so
// the defaults in common stay for a genesis that leaves them out.
func applyAttestationParams(g Genesis) {
	common.AttestationSlots = g.AttestationSlots
	if g.AttestationProducerPerMille != 0 {
		common.AttestationProducerPerMille = g.AttestationProducerPerMille
	}
	if g.AttestationBonusDenominator != 0 {
		common.AttestationBonusDenominator = g.AttestationBonusDenominator
	}
	if g.MinStakingForAttester != 0 {
		common.MinStakingForAttester = g.MinStakingForAttester
	}
}
