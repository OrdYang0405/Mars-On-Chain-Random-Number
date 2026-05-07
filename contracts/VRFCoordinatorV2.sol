// SPDX-License-Identifier: MIT
pragma solidity ^0.8.0;

import "./IVRFConsumer.sol";

/**
 * @title VRF 协调器合约
 * @dev 链上链下的信任锚点：负责接收请求、验证预言机证明、回调消费者
 *
 * @notice VRF 证明机制（简化版）:
 * - 预言机使用 ECDSA 私钥对 (requestId, randomWords) 签名，生成"证明"
 * - 协调器通过已知的预言机公钥验证签名，确保随机数未被篡改
 * - 一旦验证通过，才将随机数回调给消费者合约
 */
contract VRFCoordinatorV2 {
    // ============ 类型定义 ============

    struct Request {
        address requester;      // 发起方地址
        uint32  numWords;       // 请求的随机数个数
        bool    fulfilled;      // 是否已完成（防止重放）
        bytes32 preSeed;        // 预种子，用于约束预言机生成可验证的随机数
    }

    // ============ 状态变量 ============

    /// @notice 请求 ID -> 请求详情
    mapping(uint256 => Request) public requests;

    /// @notice 请求计数器，同时也是新的 requestId
    uint256 public requestCounter;

    /// @notice 授权的预言机公钥地址（链下预言机 ECDSA 私钥对应的地址）
    address public oracleSigner;

    /// @notice 请求者白名单（为空时允许所有地址请求）
    mapping(address => bool) public allowedRequesters;

    /// @notice 是否开启白名单模式
    bool public whitelistEnabled;

    // ============ 事件 ============

    /// @notice 当消费者发起随机数请求时触发
    event RandomWordsRequested(
        uint256 indexed requestId,
        address indexed requester,
        uint32  numWords,
        bytes32 preSeed
    );

    /// @notice 当随机数被成功回传时触发
    event RandomWordsFulfilled(
        uint256 indexed requestId,
        address indexed requester,
        uint256[] randomWords
    );

    /// @notice 预言机地址变更时触发
    event OracleSignerUpdated(address indexed oldSigner, address indexed newSigner);

    // ============ 构造函数 ============

    constructor(address _oracleSigner) {
        require(_oracleSigner != address(0), "Invalid oracle signer");
        oracleSigner = _oracleSigner;
    }

    // ============ 修饰器 ============

    modifier onlyOracle() {
        require(msg.sender == oracleSigner, "Only oracle can call");
        _;
    }

    // ============ 管理功能 ============

    /// @notice 更新预言机公钥地址
    function setOracleSigner(address _newSigner) external onlyOracle {
        require(_newSigner != address(0), "Invalid signer");
        emit OracleSignerUpdated(oracleSigner, _newSigner);
        oracleSigner = _newSigner;
    }

    /// @notice 开关白名单模式
    function setWhitelistEnabled(bool enabled) external onlyOracle {
        whitelistEnabled = enabled;
    }

    /// @notice 设置请求者白名单
    function setRequesterWhitelist(address requester, bool allowed) external onlyOracle {
        allowedRequesters[requester] = allowed;
    }

    // ============ 核心功能 ============

    /**
     * @notice 消费者调用此函数发起随机数请求
     * @param numWords 需要的随机数个数
     * @return requestId 唯一的请求 ID
     *
     * @dev 函数流程:
     *  1. 白名单检查（如启用）
     *  2. 分配 requestId
     *  3. 基于 blockhash 生成 preSeed，约束预言机后续生成的随机数
     *  4. 触发 RandomWordsRequested 事件，链下预言机监听到此事件后开始工作
     */
    function requestRandomWords(uint32 numWords) external returns (uint256 requestId) {
        if (whitelistEnabled) {
            require(allowedRequesters[msg.sender], "Requester not whitelisted");
        }

        // 使用基于时间的 preSeed：结合上一个区块哈希和计数器
        // 这使得 preSeed 在请求被包含进区块后才可被预言机获取，增加确定性
        bytes32 preSeed = keccak256(
            abi.encodePacked(blockhash(block.number - 1), requestCounter, msg.sender)
        );

        requestId = ++requestCounter;
        requests[requestId] = Request({
            requester: msg.sender,
            numWords:  numWords,
            fulfilled: false,
            preSeed:   preSeed
        });

        emit RandomWordsRequested(requestId, msg.sender, numWords, preSeed);
        return requestId;
    }

    /**
     * @notice 预言机调用此函数回传随机数（含 ECDSA 签名证明）
     * @param requestId  对应的请求 ID
     * @param randomWords 生成的随机数列表
     * @param v           ECDSA 签名 v 值
     * @param r           ECDSA 签名 r 值
     * @param s           ECDSA 签名 s 值
     *
     * @dev 证明校验流程：
     *  1. 检查请求存在且未被 fulfill
     *  2. 计算签名消息 = keccak256(requestId, randomWords, preSeed)
     *  3. 从签名中恢复签名者地址，与 oracleSigner 比对
     *  4. 签名校验通过后，回调消费者合约
     */
    function fulfillRandomWords(
        uint256   requestId,
        uint256[] calldata randomWords,
        uint8     v,
        bytes32   r,
        bytes32   s
    ) external {
        Request storage req = requests[requestId];
        require(req.requester != address(0), "Request does not exist");
        require(!req.fulfilled, "Already fulfilled");

        // --- VRF 证明校验: ECDSA 签名验证 ---
        // 构造被签名的消息：保证 randomWords 与特定的 requestId、preSeed 绑定
        // Go 预言机使用 crypto.Sign 对 message 的原始字节进行 secp256k1 签名（无 Ethereum 前缀）
        // 因此 ecrecover 必须直接使用 message，不能加 "\x19Ethereum Signed Message" 前缀
        bytes32 message = keccak256(
            abi.encodePacked(requestId, randomWords, req.preSeed)
        );

        address recoveredSigner = ecrecover(message, v, r, s);
        require(recoveredSigner == oracleSigner, "Invalid VRF proof");

        // --- 校验通过，执行回调 ---
        req.fulfilled = true;

        IVRFConsumer(req.requester).rawFulfillRandomWords(requestId, randomWords);

        emit RandomWordsFulfilled(requestId, req.requester, randomWords);
    }

    // ============ 查询函数 ============

    /// @notice 查询请求是否已完成
    function isRequestFulfilled(uint256 requestId) external view returns (bool) {
        return requests[requestId].fulfilled;
    }

    /// @notice 查询请求详情
    function getRequest(uint256 requestId)
        external
        view
        returns (address requester, uint32 numWords, bool fulfilled, bytes32 preSeed)
    {
        Request storage req = requests[requestId];
        return (req.requester, req.numWords, req.fulfilled, req.preSeed);
    }
}
