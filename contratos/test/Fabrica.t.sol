// SPDX-License-Identifier: MIT
pragma solidity 0.8.24;

import {Fabrica, Deposito} from "../src/Fabrica.sol";
import {Ficha} from "../src/Ficha.sol";

interface Vm {
    function prank(address) external;
    function expectRevert(bytes4) external;
    function assume(bool) external pure;
}

abstract contract Base {
    Vm internal constant vm = Vm(address(uint160(uint256(keccak256("hevm cheat code")))));
    address internal constant COFRE = address(0xC0F5);

    function igual(uint256 a, uint256 b, string memory oque) internal pure {
        require(a == b, oque);
    }
}

/// Como o USDT: transfer não devolve nada.
contract FichaMuda {
    mapping(address => uint256) public balanceOf;

    constructor() {
        balanceOf[msg.sender] = 1000;
    }

    function transfer(address para, uint256 valor) external {
        balanceOf[msg.sender] -= valor;
        balanceOf[para] += valor;
    }
}

contract FichaQueRecusa {
    function balanceOf(address) external pure returns (uint256) {
        return 1;
    }

    function transfer(address, uint256) external pure returns (bool) {
        return false;
    }
}

/// Chama coletar de novo no meio da própria transferência.
contract FichaReentrante {
    mapping(address => uint256) public balanceOf;
    Fabrica private fabrica;
    bytes32 private pedido;
    uint256 public reentradas;

    constructor(Fabrica f, bytes32 p) {
        (fabrica, pedido) = (f, p);
        balanceOf[f.endereco(p)] = 100;
    }

    function transfer(address para, uint256 valor) external returns (bool) {
        if (reentradas++ == 0) {
            // O saldo ainda não baixou: a segunda coleta leva tudo e a primeira falha.
            try fabrica.coletar(pedido, address(this)) {} catch {}
        }
        balanceOf[msg.sender] -= valor;
        balanceOf[para] += valor;
        return true;
    }
}

contract FabricaTest is Base {
    Fabrica private fabrica = new Fabrica(COFRE);
    Ficha private ficha = new Ficha(1_000_000e6);

    function testFuzz_QualquerUmColetaMasSoParaOCofre(bytes32 pedido, uint96 valor, address quem) public {
        valor = uint96(valor % ficha.totalSupply());
        address deposito = fabrica.endereco(pedido);
        ficha.transfer(deposito, valor);
        vm.prank(quem);
        igual(fabrica.coletar(pedido, address(ficha)), valor, "retorno");
        igual(ficha.balanceOf(COFRE), valor, "cofre");
        igual(ficha.balanceOf(deposito), 0, "deposito");
    }

    function testFuzz_SoAFabricaComandaODeposito(bytes32 pedido, address quem) public {
        vm.assume(quem != address(fabrica));
        ficha.transfer(fabrica.endereco(pedido), 1);
        fabrica.coletar(pedido, address(ficha));
        Deposito d = Deposito(fabrica.endereco(pedido));
        ficha.transfer(address(d), 10);
        vm.prank(quem);
        vm.expectRevert(Deposito.SoFabrica.selector);
        d.enviar(address(ficha), quem, 10);
    }

    function testFuzz_PedidosNaoDividemEndereco(bytes32 a, bytes32 b) public view {
        vm.assume(a != b);
        require(fabrica.endereco(a) != fabrica.endereco(b), "mesmo endereco");
    }

    function test_PagaDeNovoDepoisDeColetado() public {
        address deposito = fabrica.endereco("A1");
        ficha.transfer(deposito, 60);
        fabrica.coletar("A1", address(ficha));
        igual(fabrica.coletar("A1", address(ficha)), 0, "coleta vazia");
        ficha.transfer(deposito, 40);
        fabrica.coletar("A1", address(ficha));
        igual(ficha.balanceOf(COFRE), 100, "cofre");
    }

    function test_TokenQueNaoRespondeNada() public {
        FichaMuda muda = new FichaMuda();
        muda.transfer(fabrica.endereco("A1"), 1000);
        fabrica.coletar("A1", address(muda));
        igual(muda.balanceOf(COFRE), 1000, "cofre");
    }

    function test_TokenQueRecusa() public {
        address token = address(new FichaQueRecusa());
        vm.expectRevert(Deposito.TransferenciaRecusada.selector);
        fabrica.coletar("A1", token);
    }

    function test_ReentradaNaoDuplica() public {
        FichaReentrante token = new FichaReentrante(fabrica, "A1");
        try fabrica.coletar("A1", address(token)) {} catch {}
        require(token.balanceOf(COFRE) <= 100, "duplicou");
        igual(token.balanceOf(COFRE) + token.balanceOf(fabrica.endereco("A1")), 100, "sumiu");
    }

    function test_CofreZero() public {
        vm.expectRevert(Fabrica.CofreInvalido.selector);
        new Fabrica(address(0));
    }
}

/// Faz pagamentos e coletas ao acaso e guarda quanto deveria estar em cada lugar.
contract Acaso is Base {
    Fabrica public immutable fabrica;
    Ficha public immutable ficha;
    uint256 public enviado;
    uint256 public coletado;
    uint8 public constant PEDIDOS = 5;

    constructor() {
        fabrica = new Fabrica(COFRE);
        ficha = new Ficha(type(uint128).max);
    }

    function pagar(uint8 pedido, uint64 valor) external {
        ficha.transfer(endereco(pedido % PEDIDOS), valor);
        enviado += valor;
    }

    function coletar(uint8 pedido, address quem) external {
        vm.prank(quem);
        coletado += fabrica.coletar(bytes32(uint256(pedido % PEDIDOS)), address(ficha));
    }

    function endereco(uint8 pedido) public view returns (address) {
        return fabrica.endereco(bytes32(uint256(pedido)));
    }
}

contract FabricaInvariante is Base {
    Acaso private acaso;

    function setUp() public {
        acaso = new Acaso();
    }

    function targetContracts() public view returns (address[] memory alvos) {
        alvos = new address[](1);
        alvos[0] = address(acaso);
    }

    function invariant_NadaSomeENadaVaiParaOutroLugar() public view {
        uint256 parado;
        for (uint8 i; i < acaso.PEDIDOS(); i++) {
            parado += acaso.ficha().balanceOf(acaso.endereco(i));
        }
        uint256 cofre = acaso.ficha().balanceOf(COFRE);
        igual(cofre, acaso.coletado(), "cofre difere do coletado");
        igual(cofre + parado, acaso.enviado(), "o enviado nao fecha");
    }
}
