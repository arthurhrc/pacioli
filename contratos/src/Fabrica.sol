// SPDX-License-Identifier: MIT
pragma solidity 0.8.24;

interface IERC20 {
    function balanceOf(address) external view returns (uint256);
}

/// @notice Endereço de depósito de um pedido. Só a fábrica o comanda.
contract Deposito {
    address private immutable fabrica = msg.sender;

    error SoFabrica();
    error TransferenciaRecusada();

    function enviar(address token, address destino, uint256 valor) external {
        if (msg.sender != fabrica) revert SoFabrica();
        // Alguns tokens não devolvem nada em transfer; outros devolvem false.
        (bool ok, bytes memory r) = token.call(abi.encodeWithSignature("transfer(address,uint256)", destino, valor));
        if (!ok || (r.length != 0 && !abi.decode(r, (bool)))) revert TransferenciaRecusada();
    }
}

/// @notice Dá um endereço a cada pedido antes de gastar gás e leva o saldo ao cofre.
/// Qualquer um pode chamar coletar, porque o destino não é escolhido por quem chama.
contract Fabrica {
    address public immutable cofre;
    bytes32 public constant HASH_DO_DEPOSITO = keccak256(type(Deposito).creationCode);

    error CofreInvalido();

    event Coletado(bytes32 indexed pedido, address indexed token, uint256 valor);

    constructor(address cofre_) {
        if (cofre_ == address(0)) revert CofreInvalido();
        cofre = cofre_;
    }

    function endereco(bytes32 pedido) public view returns (address) {
        return
            address(
                uint160(uint256(keccak256(abi.encodePacked(bytes1(0xff), address(this), pedido, HASH_DO_DEPOSITO))))
            );
    }

    /// @return valor o saldo levado ao cofre; zero se não havia nada.
    function coletar(bytes32 pedido, address token) external returns (uint256 valor) {
        address deposito = endereco(pedido);
        valor = IERC20(token).balanceOf(deposito);
        if (valor == 0) return 0;
        if (deposito.code.length == 0) new Deposito{salt: pedido}();
        Deposito(deposito).enviar(token, cofre, valor);
        emit Coletado(pedido, token, valor);
    }
}
