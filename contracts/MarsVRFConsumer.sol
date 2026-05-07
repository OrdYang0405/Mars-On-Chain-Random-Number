// SPDX-License-Identifier: MIT
pragma solidity ^0.8.0;

import "./IVRFConsumer.sol";
import "./VRFCoordinatorV2.sol";

/**
 * @title MarsVRF 随机数消费者
 * @dev 演示如何使用 VRF 协调器获取可验证的链上随机数
 *
 * 使用流程:
 *  1. 调用 requestRandomWords() 发起请求
 *  2. 等待链下预言机监听并处理
 *  3. rawFulfillRandomWords() 被协调器自动回调，获取随机数
 *
 * @notice 应用场景：NFT 盲盒铸造、随机抽奖、游戏对战匹配等
 */
contract MarsVRFConsumer is IVRFConsumer {
    // ============ 常量 ============

    /// @notice VRF 协调器合约，不可变地址
    VRFCoordinatorV2 public immutable COORDINATOR;

    // ============ 状态变量 ============

    /// @notice 最近一次请求的 ID
    uint256 public s_requestId;

    /// @notice 历史随机数存储（每次请求追加）
    uint256[] public s_randomWords;

    /// @notice 请求 ID -> 对应的随机数
    mapping(uint256 => uint256[]) public s_requestIdToRandomWords;

    /// @notice 请求 ID -> 是否已收到回调
    mapping(uint256 => bool) public s_isFulfilled;

    // ============ 事件 ============

    /// @notice 当成功收到随机数时触发
    event GainRandomnessEvent(uint256 indexed requestId, uint256[] randomWords);

    /// @notice 发起请求时触发
    event RequestSent(uint256 indexed requestId, uint32 numWords);

    // ============ 构造函数 ============

    constructor(address coordinatorAddress) {
        require(coordinatorAddress != address(0), "Invalid coordinator address");
        COORDINATOR = VRFCoordinatorV2(coordinatorAddress);
    }

    // ============ 外部函数 ============

    /**
     * @notice 发起随机数请求
     * @param numWords 需要的随机数个数
     * @return requestId 请求 ID
     *
     * @dev 该函数会调用协调器合约，触发 RandomWordsRequested 事件
     */
    function requestRandomWords(uint32 numWords) external returns (uint256 requestId) {
        requestId = COORDINATOR.requestRandomWords(numWords);
        s_requestId = requestId;
        emit RequestSent(requestId, numWords);
        return requestId;
    }

    /**
     * @notice 预言机回调函数
     * @dev 仅允许 COORDINATOR 合约调用
     */
    function rawFulfillRandomWords(
        uint256 requestId,
        uint256[] memory randomWords
    ) external override {
        // 权限校验：仅协调器可调用
        require(msg.sender == address(COORDINATOR), "Only coordinator can fulfill");
        // 幂等性校验：防止重复回调
        require(!s_isFulfilled[requestId], "Already fulfilled");

        // 持久化存储
        s_isFulfilled[requestId] = true;
        s_requestIdToRandomWords[requestId] = randomWords;

        // 更新最新一批随机数
        s_randomWords = randomWords;

        emit GainRandomnessEvent(requestId, randomWords);

        // --- 以下是应用层使用示例 ---
        // 在实际场景中，你可以在这里或后续交易中使用 randomWords
        // 例如：NFT 盲盒、游戏随机结果等
    }

    // ============ 查询函数 ============

    /// @notice 获取指定请求的随机数
    function getRandomWords(uint256 requestId)
        external
        view
        returns (uint256[] memory)
    {
        require(s_isFulfilled[requestId], "Request not fulfilled yet");
        return s_requestIdToRandomWords[requestId];
    }

    /// @notice 获取最近一批随机数中的某一个
    function getRandomWord(uint256 index) external view returns (uint256) {
        require(index < s_randomWords.length, "Index out of bounds");
        return s_randomWords[index];
    }

    /// @notice 获取最近一批随机数的数量
    function getRandomWordsCount() external view returns (uint256) {
        return s_randomWords.length;
    }
}
