const { expect } = require("chai");
const { ethers } = require("hardhat");

/**
 * VRF 合约端到端测试
 *
 * 签名流程（与 Go 预言机保持一致）:
 *  Go:   crypto.Sign(keccak256(packed), privateKey)  // 原始 secp256k1 签名
 *  JS:   SigningKey.sign(keccak256(packed))           // 同上
 *  Sol:  ecrecover(keccak256(packed), v, r, s)       // 直接 recover
 */

describe("VRF Randomness", function () {
  let coordinator, consumer;
  let deployer, attacker;
  let oracleWallet;

  // keccak256(abi.encodePacked(requestId, randomWords, preSeed))
  // 必须与 Solidity 和 Go 严格一致
  function hashMessage(requestId, randomWords, preSeed) {
    return ethers.solidityPackedKeccak256(
      ["uint256", "uint256[]", "bytes32"],
      [requestId, randomWords, preSeed]
    );
  }

  // 原始 ECDSA 签名（无 Ethereum 前缀，匹配 Go crypto.Sign）
  function signRawHash(privateKey, digest) {
    const key = new ethers.SigningKey(privateKey);
    return key.sign(digest);
  }

  before(async function () {
    [deployer] = await ethers.getSigners();

    oracleWallet = ethers.Wallet.createRandom();
    attacker = new ethers.Wallet(
      ethers.Wallet.createRandom().privateKey,
      ethers.provider
    );

    // 给 attacker 转 ETH 用于发送交易
    await deployer.sendTransaction({
      to: attacker.address,
      value: ethers.parseEther("10"),
    });
  });

  it("step 1: 部署合约", async function () {
    const oracleAddr = oracleWallet.address;
    console.log("  Oracle signer address:", oracleAddr);

    const VRFCoordinatorV2 = await ethers.getContractFactory("VRFCoordinatorV2");
    coordinator = await VRFCoordinatorV2.deploy(oracleAddr);
    await coordinator.waitForDeployment();
    console.log("  Coordinator deployed at:", await coordinator.getAddress());

    expect(await coordinator.oracleSigner()).to.equal(oracleAddr);

    const MarsVRFConsumer = await ethers.getContractFactory("MarsVRFConsumer");
    consumer = await MarsVRFConsumer.deploy(await coordinator.getAddress());
    await consumer.waitForDeployment();
    console.log("  Consumer deployed at:", await consumer.getAddress());
  });

  it("step 2: 发起随机数请求", async function () {
    const tx = await consumer.connect(deployer).requestRandomWords(2);
    const receipt = await tx.wait();

    // 从事件中提取 requestId 和 preSeed
    const coordAddr = await coordinator.getAddress();
    const event = receipt.logs.find(
      (log) => log.address === coordAddr
    );
    const parsed = coordinator.interface.parseLog({
      topics: event.topics,
      data: event.data,
    });
    const requestId = parsed.args.requestId;
    const preSeed = parsed.args.preSeed;

    expect(requestId).to.equal(1n);
    expect(parsed.args.requester).to.equal(await consumer.getAddress());
    expect(parsed.args.numWords).to.equal(2);
    expect(preSeed).to.not.equal(ethers.ZeroHash);

    console.log("  requestId:", requestId.toString());
    console.log("  preSeed:", preSeed);

    this.requestId = requestId;
    this.preSeed = preSeed;
  });

  it("step 3: 用 oracle 私钥签名并提交随机数", async function () {
    const requestId = this.requestId;
    const preSeed = this.preSeed;

    const randomWords = [
      "0xdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
      "0xcafebabecafebabecafebabecafebabecafebabecafebabecafebabecafebabe",
    ];

    // 计算 keccak256(abi.encodePacked(requestId, randomWords, preSeed))
    const message = hashMessage(requestId, randomWords, preSeed);
    const messageBytes = ethers.getBytes(message);

    // 原始 ECDSA 签名（与 Go crypto.Sign 一致）
    const sig = signRawHash(oracleWallet.privateKey, messageBytes);

    // 调用 fulfillRandomWords
    const consumerAddr = await consumer.getAddress();
    await expect(
      coordinator
        .connect(deployer)
        .fulfillRandomWords(requestId, randomWords, sig.v, sig.r, sig.s)
    )
      .to.emit(coordinator, "RandomWordsFulfilled")
      .withArgs(requestId, consumerAddr, randomWords);

    console.log("  ✅ Fulfill success!");
    this.randomWords = randomWords;
  });

  it("step 4: 验证消费者合约正确接收到随机数", async function () {
    const requestId = this.requestId;
    const randomWords = this.randomWords;

    const stored = await consumer.getRandomWords(requestId);
    expect(stored.length).to.equal(2);
    expect(stored[0]).to.equal(randomWords[0]);
    expect(stored[1]).to.equal(randomWords[1]);

    const latest0 = await consumer.getRandomWord(0);
    expect(latest0).to.equal(randomWords[0]);

    const count = await consumer.getRandomWordsCount();
    expect(count).to.equal(2);

    const fulfilled = await coordinator.isRequestFulfilled(requestId);
    expect(fulfilled).to.equal(true);

    console.log("  ✅ 消费者合约随机数验证通过");
  });

  it("step 5: ❌ 无效签名应被拒绝", async function () {
    // 先发起一个新请求
    const tx = await consumer.connect(deployer).requestRandomWords(1);
    const receipt = await tx.wait();
    const coordAddr = await coordinator.getAddress();
    const event = receipt.logs.find((log) => log.address === coordAddr);
    const parsed = coordinator.interface.parseLog({ topics: event.topics, data: event.data });
    const newRequestId = parsed.args.requestId;
    console.log("  New requestId for invalid sig test:", newRequestId.toString());

    // 用 attacker 私钥签名（非 oracle 私钥）
    const sig = signRawHash(
      attacker.privateKey,
      ethers.getBytes(hashMessage(newRequestId, [0xdead], parsed.args.preSeed))
    );

    await expect(
      coordinator
        .connect(deployer)
        .fulfillRandomWords(newRequestId, [0xdead], sig.v, sig.r, sig.s)
    ).to.be.revertedWith("Invalid VRF proof");

    console.log("  ✅ 无效签名被正确拒绝");
  });

  it("step 6: ❌ 重复回调应被拒绝", async function () {
    const requestId = this.requestId;
    const randomWords = this.randomWords;
    const preSeed = this.preSeed;

    const message = hashMessage(requestId, randomWords, preSeed);
    const sig = signRawHash(
      oracleWallet.privateKey,
      ethers.getBytes(message)
    );

    await expect(
      coordinator
        .connect(deployer)
        .fulfillRandomWords(requestId, randomWords, sig.v, sig.r, sig.s)
    ).to.be.revertedWith("Already fulfilled");

    console.log("  ✅ 重复回调被正确拒绝");
  });

  it("step 7: ❌ 非协调器调用 rawFulfillRandomWords 应被拒绝", async function () {
    await expect(
      consumer.connect(attacker).rawFulfillRandomWords(0, [])
    ).to.be.revertedWith("Only coordinator can fulfill");

    console.log("  ✅ 权限校验通过");
  });
});
