package main

import (
	"crypto/ecdsa"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"log"
	"math/big"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
)

// ============================================================
//  VRF Oracle Node — 链下预言机节点
//  核心流程:
//    1. 通过 WebSocket 订阅链上 RandomWordsRequested 事件
//    2. 使用 crypto/rand 生成高质量随机数
//    3. 使用操作者私钥对随机数进行 ECDSA 签名（VRF 证明）
//    4. 将随机数 + 签名提交到 VRFCoordinator.fulfillRandomWords()
// ============================================================

// VRFCoordinatorABI 是协调器合约的 ABI 定义
// 从合约编译结果中提取，这里列出需要用到的函数签名
const VRFCoordinatorABI = `[
	{
		"inputs": [
			{"name": "requestId", "type": "uint256"},
			{"name": "randomWords", "type": "uint256[]"},
			{"name": "v", "type": "uint8"},
			{"name": "r", "type": "bytes32"},
			{"name": "s", "type": "bytes32"}
		],
		"name": "fulfillRandomWords",
		"outputs": [],
		"stateMutability": "nonpayable",
		"type": "function"
	}
]`

// RandomWordsRequestedEvent 对应链上事件的结构
type RandomWordsRequestedEvent struct {
	RequestId *big.Int
	Requester common.Address
	NumWords  uint32
	PreSeed   [32]byte
}

func main() {
	// ============ 配置参数（通过环境变量注入） ============
	rpcWS := getEnv("ETH_WS_URL", "wss://sepolia.infura.io/ws/v3/YOUR-PROJECT-ID")
	coordinatorAddr := getEnv("COORDINATOR_ADDRESS", "0xYourCoordinatorContractAddress")
	privateKeyHex := getEnv("ORACLE_PRIVATE_KEY", "your-private-key-hex-without-0x")

	// ============ 连接以太坊节点 ============
	client, err := ethclient.Dial(rpcWS)
	if err != nil {
		log.Fatalf("Failed to connect to Ethereum node: %v", err)
	}
	defer client.Close()

	chainID, err := client.ChainID(nil)
	if err != nil {
		log.Fatalf("Failed to get chain ID: %v", err)
	}
	log.Printf("Connected to chain ID: %s", chainID.String())

	// ============ 加载操作者私钥 ============
	privateKey, err := crypto.HexToECDSA(strings.TrimPrefix(privateKeyHex, "0x"))
	if err != nil {
		log.Fatalf("Failed to load private key: %v", err)
	}
	operatorAddress := crypto.PubkeyToAddress(privateKey.PublicKey)
	log.Printf("Oracle operator address: %s", operatorAddress.Hex())

	// ============ 解析合约 ABI ============
	parsedABI, err := abi.JSON(strings.NewReader(VRFCoordinatorABI))
	if err != nil {
		log.Fatalf("Failed to parse ABI: %v", err)
	}

	coordinator := common.HexToAddress(coordinatorAddr)

	// ============ 构造事件签名哈希 ============
	// event RandomWordsRequested(uint256 indexed requestId, address indexed requester, uint32 numWords, bytes32 preSeed)
	eventSignature := crypto.Keccak256Hash(
		[]byte("RandomWordsRequested(uint256,address,uint32,bytes32)"),
	)

	// ============ 订阅事件日志 ============
	query := ethereum.FilterQuery{
		Addresses: []common.Address{coordinator},
		Topics:    [][]common.Hash{{eventSignature}},
	}

	logs := make(chan types.Log)
	sub, err := client.SubscribeFilterLogs(nil, query, logs)
	if err != nil {
		log.Fatalf("Failed to subscribe to logs: %v", err)
	}
	defer sub.Unsubscribe()

	log.Println("Oracle node is listening for RandomWordsRequested events...")

	// ============ 信号处理（优雅退出） ============
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	// ============ 主事件循环 ============
	for {
		select {
		case err := <-sub.Err():
			log.Printf("Subscription error: %v", err)
			return

		case <-sigCh:
			log.Println("Received shutdown signal, exiting...")
			return

		case vLog := <-logs:
			go handleEvent(vLog, client, privateKey, coordinator, parsedABI, chainID)
		}
	}
}

// handleEvent 处理单个 RandomWordsRequested 事件
func handleEvent(
	vLog types.Log,
	client *ethclient.Client,
	privateKey *ecdsa.PrivateKey,
	coordinatorAddr common.Address,
	parsedABI abi.ABI,
	chainID *big.Int,
) {
	// 1. 解析事件参数
	event, err := parseRandomWordsRequestedEvent(vLog)
	if err != nil {
		log.Printf("Failed to parse event: %v", err)
		return
	}

	log.Printf(
		"Received request: id=%s, requester=%s, numWords=%d",
		event.RequestId.String(),
		event.Requester.Hex(),
		event.NumWords,
	)

	// 2. 使用 crypto/rand 生成安全的随机数
	randomWords := make([]*big.Int, event.NumWords)
	for i := uint32(0); i < event.NumWords; i++ {
		// 生成 256 位安全随机数
		randomBytes := make([]byte, 32)
		_, err := rand.Read(randomBytes)
		if err != nil {
			log.Printf("Failed to generate random number: %v", err)
			return
		}
		randomWords[i] = new(big.Int).SetBytes(randomBytes)
	}

	log.Printf("Generated random words: %v", randomWords)

	// 3. 构造 VRF 证明（ECDSA 签名）
	//    签名消息 = keccak256(requestId, randomWords, preSeed)
	//    这确保了随机数绑定到特定的请求和预种子，预言机无法伪造
	signature, err := generateVRFProof(
		privateKey,
		event.RequestId,
		randomWords,
		event.PreSeed,
	)
	if err != nil {
		log.Printf("Failed to generate VRF proof: %v", err)
		return
	}

	// 4. 解构签名
	//    Ethereum 签名格式: [r (32 bytes) | s (32 bytes) | v (1 byte)]
	v := signature[64]
	if v < 27 {
		v += 27
	}
	r := [32]byte{}
	s := [32]byte{}
	copy(r[:], signature[:32])
	copy(s[:], signature[32:64])

	// 5. 构造并发送 fulfillRandomWords 交易
	tx, err := sendFulfillTransaction(
		client, privateKey, parsedABI,
		coordinatorAddr, chainID,
		event.RequestId, randomWords,
		v, r, s,
	)
	if err != nil {
		log.Printf("Failed to send fulfill transaction: %v", err)
		return
	}

	log.Printf("Fulfill transaction submitted: tx=%s, requestId=%s",
		tx.Hash().Hex(), event.RequestId.String())
}

// parseRandomWordsRequestedEvent 从日志中解析事件参数
func parseRandomWordsRequestedEvent(vLog types.Log) (*RandomWordsRequestedEvent, error) {
	if len(vLog.Topics) < 3 {
		return nil, fmt.Errorf("invalid event: insufficient topics")
	}
	if len(vLog.Data) < 64 {
		return nil, fmt.Errorf("invalid event: insufficient data")
	}

	event := &RandomWordsRequestedEvent{
		RequestId: new(big.Int).SetBytes(vLog.Topics[1].Bytes()),
		Requester: common.BytesToAddress(vLog.Topics[2].Bytes()),
	}

	// Data 部分: numWords (uint32, 32字节对齐) + preSeed (bytes32)
	numWordsBytes := make([]byte, 4)
	copy(numWordsBytes[0:4], vLog.Data[28:32]) // uint32 在右对齐的 32 字节末尾
	event.NumWords = binary.BigEndian.Uint32(numWordsBytes)

	copy(event.PreSeed[:], vLog.Data[32:64])

	return event, nil
}

// generateVRFProof 使用私钥对 (requestId, randomWords, preSeed) 进行签名
// 作为 VRF 证明
//
// 注意：编码方式必须与 Solidity 的 abi.encodePacked(uint256,uint256[],bytes32) 严格一致
// - uint256: 固定 32 字节，大端序（不能使用 big.Int.Bytes() 的可变长度编码）
// - uint256[]: 无长度前缀，每个元素固定 32 字节
// - bytes32: 固定 32 字节
func generateVRFProof(
	key *ecdsa.PrivateKey,
	requestId *big.Int,
	randomWords []*big.Int,
	preSeed [32]byte,
) ([]byte, error) {
	// 编码 requestId 为固定 32 字节（匹配 Solidity encodePacked 对 uint256 的处理）
	requestIdBytes := make([]byte, 32)
	requestId.FillBytes(requestIdBytes)

	message := crypto.Keccak256Hash(
		append(requestIdBytes, encodeRandomWords(randomWords)...),
		preSeed[:],
	)

	// 使用 Ethereum 签名格式进行签名
	signature, err := crypto.Sign(message.Bytes(), key)
	if err != nil {
		return nil, fmt.Errorf("signing failed: %w", err)
	}

	return signature, nil
}

// sendFulfillTransaction 构造并发送 fulfillRandomWords 交易
func sendFulfillTransaction(
	client *ethclient.Client,
	privateKey *ecdsa.PrivateKey,
	parsedABI abi.ABI,
	coordinatorAddr common.Address,
	chainID *big.Int,
	requestId *big.Int,
	randomWords []*big.Int,
	v uint8,
	r [32]byte,
	s [32]byte,
) (*types.Transaction, error) {
	// 将 randomWords 转换为 uint256[] 格式
	words := make([]*big.Int, len(randomWords))
	for i, w := range randomWords {
		words[i] = w
	}

	// 编码函数调用数据
	inputData, err := parsedABI.Pack("fulfillRandomWords", requestId, words, v, r, s)
	if err != nil {
		return nil, fmt.Errorf("ABI pack failed: %w", err)
	}

	// 创建交易签名器
	auth, err := bind.NewKeyedTransactorWithChainID(privateKey, chainID)
	if err != nil {
		return nil, fmt.Errorf("failed to create transactor: %w", err)
	}

	// 估算 Gas 限制
	gasLimit, err := client.EstimateGas(nil, ethereum.CallMsg{
		From: auth.From,
		To:   &coordinatorAddr,
		Data: inputData,
	})
	if err != nil {
		// 如果估算失败，使用一个安全的默认值
		gasLimit = 300000
		log.Printf("Gas estimation failed, using default: %d", gasLimit)
	}

	// 获取建议 Gas 价格
	gasPrice, err := client.SuggestGasPrice(nil)
	if err != nil {
		gasPrice = big.NewInt(10_000_000_000) // 10 Gwei 兜底
		log.Printf("Gas price suggestion failed, using default: %s", gasPrice.String())
	}

	// 构造交易
	nonce, err := client.PendingNonceAt(nil, auth.From)
	if err != nil {
		return nil, fmt.Errorf("failed to get nonce: %w", err)
	}

	tx := types.NewTransaction(
		nonce,
		coordinatorAddr,
		big.NewInt(0), // 不发送 ETH
		gasLimit,
		gasPrice,
		inputData,
	)

	signedTx, err := auth.Signer(auth.From, tx)
	if err != nil {
		return nil, fmt.Errorf("failed to sign tx: %w", err)
	}

	err = client.SendTransaction(nil, signedTx)
	if err != nil {
		return nil, fmt.Errorf("failed to send tx: %w", err)
	}

	return signedTx, nil
}

// encodeRandomWords 将 []*big.Int 编码为字节数组（用于签名）
func encodeRandomWords(words []*big.Int) []byte {
	var data []byte
	for _, w := range words {
		b := make([]byte, 32)
		w.FillBytes(b)
		data = append(data, b...)
	}
	return data
}

// getEnv 读取环境变量，如果不存在则返回默认值
func getEnv(key, defaultVal string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultVal
}
