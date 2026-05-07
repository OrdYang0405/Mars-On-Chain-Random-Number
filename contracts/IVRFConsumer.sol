// SPDX-License-Identifier: MIT
pragma solidity ^0.8.0;

/**
 * @title VRF 消费者接口
 * @dev 所有需要获取随机数的合约都必须实现此接口
 */
interface IVRFConsumer {
    function rawFulfillRandomWords(uint256 requestId, uint256[] memory randomWords) external;
}
