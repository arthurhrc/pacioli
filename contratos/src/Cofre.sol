// SPDX-License-Identifier: MIT
pragma solidity 0.8.24;

/// @notice Guarda o que foi coletado e paga cada pedido de saída no máximo uma vez.
/// Um id encerrado, por pagamento ou cancelamento, nunca mais é aceito. Por isso
/// quem envia pode tentar de novo sem medo: errar o nonce custa gás, não dinheiro.
contract Cofre {
    address public immutable operador;
    mapping(bytes32 id => bool) public encerrado;

    error OperadorInvalido();
    error SoOperador();
    error JaEncerrado();
    error TransferenciaRecusada();

    event Pago(bytes32 indexed id, address indexed token, address indexed para, uint256 valor);
    event Cancelado(bytes32 indexed id);

    constructor(address operador_) {
        if (operador_ == address(0)) revert OperadorInvalido();
        operador = operador_;
    }

    function pagar(bytes32 id, address token, address para, uint256 valor) external {
        _encerrar(id);
        (bool ok, bytes memory r) = token.call(abi.encodeWithSignature("transfer(address,uint256)", para, valor));
        // Uma conta sem código aceita qualquer chamada, e o pagamento constaria sem ter saído.
        if (!ok || token.code.length == 0 || (r.length != 0 && !abi.decode(r, (bool)))) revert TransferenciaRecusada();
        emit Pago(id, token, para, valor);
    }

    function cancelar(bytes32 id) external {
        _encerrar(id);
        emit Cancelado(id);
    }

    function _encerrar(bytes32 id) private {
        if (msg.sender != operador) revert SoOperador();
        if (encerrado[id]) revert JaEncerrado();
        encerrado[id] = true;
    }
}
