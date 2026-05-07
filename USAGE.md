# VRF 链上链下去中心化随机数 — 使用文档

## 架构总览

```
┌─────────────────────────────────────────────────────┐
│                     用户 / DApp                       │
│  ┌──────────────────────────────────────────────┐   │
│  │        MarsVRFConsumer (消费者合约)             │   │
│  │  ① requestRandomWords()  ③ rawFulfillRandom() │   │
│  └──────────┬────────────────────▲───────────────┘   │
│             │                    │                    │
│        调用  │              回调  │                    │
│             │                    │                    │
│  ┌──────────▼────────────────────┴───────────────┐   │
│  │     VRFCoordinatorV2 (协调器合约)               │   │
│  │  ① 记录请求 → emit 事件    ③ 校验签名 → 路由回调  │   │
│  └──────────┬────────────────────────────────────┘   │
│             │ 事件日志                                │
└─────────────┼────────────────────────────────────────┘
              │ 监听
     ┌────────▼────────┐     ② crypto/rand 生成随机数
     │  Go Oracle 节点  │━━━ ② ECDSA 签名(VRF 证明)
     │  (链下)          │━━━ ③ 提交 fulfillRandomWords
     └─────────────────┘
```

## 项目文件

```
On-chain-random-number/
├── contracts/
│   ├── IVRFConsumer.sol          # 消费者接口（必须实现）
│   ├── VRFCoordinatorV2.sol      # 协调器合约（核心 + VRF 证明校验）
│   └── MarsVRFConsumer.sol        # 消费者示例
├── oracle/
│   ├── go.mod                    # Go 模块配置
│   └── main.go                   # 预言机节点实现
├── 链上链下结合的去中心化随机数.md  # 原始文档
├── test/
│   └── VRFTest.js                    # 端到端测试（7 项全覆盖）
├── hardhat.config.js                  # Hardhat 配置
├── package.json                       # Node 依赖
└── USAGE.md                           # 本文件
```

---

## 一、部署前准备

### 1.1 工具链要求

| 工具 | 版本 | 用途 |
|------|------|------|
| Node.js | ≥ 18 | Hardhat 合约编译部署 |
| Go | ≥ 1.21 | 预言机节点编译运行 |
| Infura / Alchemy 账号 | — | 获取 Sepolia RPC/WS 端点 |

### 1.2 生成预言机密钥对

预言机需要一个独立的 ECDSA 私钥用于 VRF 签名证明：

```bash
# 使用 openssl 生成
openssl ecparam -name secp256k1 -genkey -noout -out oracle-key.pem
openssl ec -in oracle-key.pem -text -noout 2>/dev/null | head -5

# 或使用 cast (foundry)
cast wallet new --json
# 输出中包含私钥和地址
```

**重要**：部署协调器合约时需要传入预言机公钥对应的 `address`（由私钥推导得出）。`go run main.go` 启动时会打印该地址。

---

## 二、智能合约编译与部署

### 2.1 初始化 Hardhat 项目

```bash
cd On-chain-random-number
npm init -y
npm install --save-dev hardhat @nomicfoundation/hardhat-toolbox
npx hardhat init
```

将 `contracts/` 目录下的 3 个 Solidity 文件复制到 `contracts/`。

### 2.2 编写部署脚本

```javascript
// hardhat.config.js 中配置 Sepolia 网络
require("@nomicfoundation/hardhat-toolbox");

module.exports = {
  solidity: "0.8.20",
  networks: {
    sepolia: {
      url: process.env.SEPOLIA_RPC_URL || "",
      accounts: [process.env.DEPLOYER_PRIVATE_KEY || ""],
    },
  },
};
```

```javascript
// scripts/deploy.js
const hre = require("hardhat");

async function main() {
  // 替换为你的预言机地址（由私钥推导）
  const ORACLE_SIGNER = "0xYourOracleSignerAddress";

  // 1. 部署 VRFCoordinatorV2
  const VRFCoordinatorV2 = await hre.ethers.getContractFactory("VRFCoordinatorV2");
  const coordinator = await VRFCoordinatorV2.deploy(ORACLE_SIGNER);
  await coordinator.waitForDeployment();
  console.log("Coordinator deployed at:", await coordinator.getAddress());

  // 2. 部署 MarsVRFConsumer
  const MarsVRFConsumer = await hre.ethers.getContractFactory("MarsVRFConsumer");
  const consumer = await MarsVRFConsumer.deploy(await coordinator.getAddress());
  await consumer.waitForDeployment();
  console.log("Consumer deployed at:", await consumer.getAddress());
}

main().catch(console.error);
```

```bash
npx hardhat run scripts/deploy.js --network sepolia
```

### 2.3 记录部署输出

部署后记录以下信息，预言机节点需要：

- `Coordinator 合约地址`
- `Consumer 合约地址`
- `预言机私钥`（部署时传入地址对应的私钥）

---

## 三、启动预言机节点

### 3.1 安装 Go 依赖

```bash
cd oracle
go mod tidy  # 下载 go-ethereum 等依赖
```

### 3.2 配置环境变量

```bash
# Windows (PowerShell)
$env:ETH_WS_URL = "wss://sepolia.infura.io/ws/v3/YOUR-PROJECT-ID"
$env:COORDINATOR_ADDRESS = "0x部署的Coordinator地址"
$env:ORACLE_PRIVATE_KEY = "预言机私钥(hex格式，不含0x前缀)"

# 或使用 .env 文件 (通过 direnv 或手动 source)
# Linux / macOS
# export ETH_WS_URL="wss://sepolia.infura.io/ws/v3/YOUR-PROJECT-ID"
# export COORDINATOR_ADDRESS="0x..."
# export ORACLE_PRIVATE_KEY="..."
```

### 3.3 启动

```bash
go run main.go
```

预期输出：

```
Connected to chain ID: 11155111
Oracle operator address: 0xYOUR_ORACLE_ADDRESS
Oracle node is listening for RandomWordsRequested events...
```

---

## 四、端到端使用流程

### 4.1 消费者合约发起请求

可通过区块浏览器（Etherscan）或脚本调用：

```javascript
// scripts/request.js
const hre = require("hardhat");

async function main() {
  const consumerAddr = "0x你的Consumer合约地址";
  const consumer = await hre.ethers.getContractAt("MarsVRFConsumer", consumerAddr);

  const tx = await consumer.requestRandomWords(1); // 请求 1 个随机数
  const receipt = await tx.wait();

  // 从事件中获取 requestId
  const event = receipt.logs.find(
    log => consumer.interface.parseLog(log)?.name === "RequestSent"
  );
  const requestId = event.args.requestId;
  console.log("Request ID:", requestId.toString());
}

main().catch(console.error);
```

### 4.2 预言机自动处理

预言机日志输出：

```
Received request: id=1, requester=0xConsumerAddr, numWords=1
Generated random words: [115792089237316195423570985008687907853269984665640564039457584007913129639935]
Fulfill transaction submitted: tx=0x..., requestId=1
```

### 4.3 查询随机数

```javascript
// 获取指定 requestId 的随机数
const randomWords = await consumer.getRandomWords(1);
console.log("Random number:", randomWords[0].toString());

// 或获取最近一批
const latest = await consumer.getRandomWord(0);
console.log("Latest random:", latest.toString());
```

---

## 五、安全机制说明

### 5.1 VRF 证明验证流程

```
链下预言机:
  1. 用 crypto/rand 生成 256 位安全随机数
  2. 对 (requestId, randomWords, preSeed) 做 ECDSA 签名 = VRF 证明

链上协调器:
  1. ecrecover 从签名恢复签名者地址
  2. require(recoveredSigner == oracleSigner) — 验证通过才回调
```

### 5.2 安全边界

| 攻击向量 | 防御 |
|---------|------|
| 矿工操纵区块参数 | 随机数生成在链下，矿工无法影响 |
| 预言机提交虚假数字 | 签名绑定 (requestId, randomWords, preSeed)，无法伪造 |
| 重放攻击 | `fulfilled` 状态标记 + require 检查 |
| 抢先交易 (front-running) | `fulfillRandomWords` 无权限检查，任何人可调用；但签名绑定具体参数，无法篡改内容 |

---

## 六、本地测试验证

### 6.1 运行测试套件

```bash
cd On-chain-random-number
npm install --save-dev hardhat @nomicfoundation/hardhat-ethers @nomicfoundation/hardhat-chai-matchers ethers chai
npx hardhat test test/VRFTest.js
```

### 6.2 测试覆盖（7 项）

| # | 测试项 | 说明 |
|---|--------|------|
| 1 | 部署合约 | Coordinator 和 Consumer 正确部署，oracleSigner 正确设置 |
| 2 | 发起请求 | `requestRandomWords` 发出事件，requestId 自增，preSeed 非零 |
| 3 | 签名回传 | 原始 ECDSA 签名（匹配 Go `crypto.Sign`）通过链上校验 |
| 4 | 数据验证 | Consumer 存储的随机数与签名时一致，查询函数正常工作 |
| 5 | 无效签名拒绝 | 非 oracle 私钥签名的证明被 `ecrecover` 校验拦截 |
| 6 | 重放攻击防御 | 同一 requestId 二次 fulfill 被 `Already fulfilled` 拦截 |
| 7 | 权限控制 | 非 Coordinator 地址调用 `rawFulfillRandomWords` 被拦截 |

### 6.3 Go 预言机编译验证

```bash
cd oracle
go mod tidy
go build -o vrf-oracle.exe .
```

编译成功后可以直接运行（需配置环境变量连接以太坊节点）。

---

## 七、常见问题

### Q: Gas 估算失败怎么办？

`EstimateGas` 可能因节点配置或签名校验模拟失败而退化到默认值 300000。这是兜底行为，不影响正常提交。如果频繁失败，可以在 `sendFulfillTransaction` 中手动设置固定 gasLimit。

### Q: 如何处理多并发请求？

当前实现为每个请求启动 goroutine，nonce 管理使用 `PendingNonceAt` + 顺序交易。在高并发下可能出现 nonce 冲突。生产环境建议：
- 使用 nonce 管理队列，逐个提交交易
- 或在 `handleEvent` 中使用串行处理（去掉 `go` 关键字）

### Q: `abi.encodePacked` 在不同语言间的一致性？

这是最容易出错的地方。注意：

- Solidity `abi.encodePacked(uint256)` 输出 **固定 32 字节**
- Go `big.Int.Bytes()` 输出 **可变长度**，必须用 `FillBytes(buf)` 补零到 32 字节
- 数组在 packed 编码中**不带长度前缀**，只是元素首尾相连

### Q: 支持哪些网络？

只要兼容 EVM 的网络都支持（以太坊 Sepolia、Goerli、Polygon、BNB Chain 等）。只需更换 RPC 地址。

---

## 八、生产环境改进建议

1. **密钥管理**：使用 AWS KMS / HashiCorp Vault 管理预言机私钥，避免明文环境变量
2. **事件确认数**：监听事件时等待 `FINALITY_THRESHOLD` 个区块确认后才处理，防止链重组回滚
3. **Gas 策略**：使用 EIP-1559 `maxPriorityFeePerGas` 替代固定 gasPrice
4. **多节点共识**：部署多个预言机节点，协调器合约聚合多签名结果
5. **Staking 经济**：预言机质押代币，作恶或离线时罚没（slashing）
