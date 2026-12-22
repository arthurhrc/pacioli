// SPDX-License-Identifier: MIT
pragma solidity 0.8.24;

/// @notice Token de teste com seis casas, como as stablecoins em dólar. Não tem valor.
contract Ficha {
    string public constant name = "Ficha de teste";
    string public constant symbol = "FICHA";
    uint8 public constant decimals = 6;
    uint256 public totalSupply;

    mapping(address => uint256) public balanceOf;

    event Transfer(address indexed from, address indexed to, uint256 value);

    constructor(uint256 total) {
        totalSupply = total;
        balanceOf[msg.sender] = total;
        emit Transfer(address(0), msg.sender, total);
    }

    function transfer(address para, uint256 valor) external returns (bool) {
        balanceOf[msg.sender] -= valor;
        balanceOf[para] += valor;
        emit Transfer(msg.sender, para, valor);
        return true;
    }
}
