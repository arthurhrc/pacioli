// SPDX-License-Identifier: MIT
pragma solidity 0.8.24;

import {Base, FichaMuda, FichaQueRecusa} from "./Fabrica.t.sol";
import {Cofre} from "../src/Cofre.sol";
import {Ficha} from "../src/Ficha.sol";

/// Tenta pagar o mesmo id outra vez no meio da transferência.
contract FichaInsistente {
    mapping(address => uint256) public balanceOf;
    bool public segundaPassou;

    function dar(address para, uint256 valor) external {
        balanceOf[para] = valor;
    }

    function transfer(address para, uint256 valor) external returns (bool) {
        balanceOf[msg.sender] -= valor;
        balanceOf[para] += valor;
        try Operador(Cofre(msg.sender).operador()).pagar("P1", para, valor) {
            segundaPassou = true;
        } catch {}
        return true;
    }
}

contract Operador {
    Cofre public immutable cofre = new Cofre(address(this));
    address public token;

    constructor(address token_) {
        token = token_;
    }

    function pagar(bytes32 id, address para, uint256 valor) external {
        cofre.pagar(id, token, para, valor);
    }
}

contract CofreTest is Base {
    Cofre private cofre = new Cofre(address(this));
    Ficha private ficha = new Ficha(1_000_000e6);
    address private constant ANA = address(0xA4A);

    function setUp() public {
        ficha.transfer(address(cofre), 1000);
    }

    function test_PagaUmaVezSo() public {
        cofre.pagar("P1", address(ficha), ANA, 40);
        vm.expectRevert(Cofre.JaEncerrado.selector);
        cofre.pagar("P1", address(ficha), ANA, 40);
        vm.expectRevert(Cofre.JaEncerrado.selector);
        cofre.cancelar("P1");
        igual(ficha.balanceOf(ANA), 40, "pagou diferente de uma vez");
    }

    function test_CanceladoNaoPaga() public {
        cofre.cancelar("P1");
        vm.expectRevert(Cofre.JaEncerrado.selector);
        cofre.pagar("P1", address(ficha), ANA, 40);
        igual(ficha.balanceOf(ANA), 0, "pagou depois de cancelar");
    }

    function test_FalhaNaoEncerra() public {
        vm.expectRevert(Cofre.TransferenciaRecusada.selector);
        cofre.pagar("P1", address(ficha), ANA, 5000);
        cofre.pagar("P1", address(ficha), ANA, 1000);
        igual(ficha.balanceOf(ANA), 1000, "nao conseguiu tentar de novo");
    }

    function testFuzz_SoOOperador(address quem, bytes32 id) public {
        vm.assume(quem != address(this));
        vm.prank(quem);
        vm.expectRevert(Cofre.SoOperador.selector);
        cofre.pagar(id, address(ficha), quem, 1);
        vm.prank(quem);
        vm.expectRevert(Cofre.SoOperador.selector);
        cofre.cancelar(id);
    }

    function test_TokensDificeis() public {
        FichaMuda muda = new FichaMuda();
        muda.transfer(address(cofre), 1000);
        cofre.pagar("P1", address(muda), ANA, 1000);
        igual(muda.balanceOf(ANA), 1000, "token mudo");

        address recusa = address(new FichaQueRecusa());
        vm.expectRevert(Cofre.TransferenciaRecusada.selector);
        cofre.pagar("P2", recusa, ANA, 1);

        vm.expectRevert(Cofre.TransferenciaRecusada.selector);
        cofre.pagar("P3", address(0x1234), ANA, 1);
    }

    function test_ReentradaNaoPagaDeNovo() public {
        FichaInsistente token = new FichaInsistente();
        Operador op = new Operador(address(token));
        token.dar(address(op.cofre()), 100);
        op.pagar("P1", ANA, 40);
        require(!token.segundaPassou(), "pagou na reentrada");
        igual(token.balanceOf(ANA), 40, "valor");
    }

    function test_OperadorZero() public {
        vm.expectRevert(Cofre.OperadorInvalido.selector);
        new Cofre(address(0));
    }
}

/// Paga e cancela ao acaso, repetindo ids de propósito.
contract AcasoNoCofre is Base {
    Cofre public immutable cofre = new Cofre(address(this));
    Ficha public immutable ficha = new Ficha(type(uint128).max);
    uint256 public deveTerSaido;
    uint256 public repetidos;
    mapping(uint8 => bool) private fechado;

    constructor() {
        ficha.transfer(address(cofre), type(uint128).max);
    }

    function agir(uint8 id, uint64 valor, bool cancela) external {
        id %= 16;
        bool ok;
        if (cancela) {
            (ok,) = address(cofre).call(abi.encodeCall(Cofre.cancelar, (bytes32(uint256(id)))));
        } else {
            (ok,) = address(cofre)
                .call(abi.encodeCall(Cofre.pagar, (bytes32(uint256(id)), address(ficha), address(0xA4A), valor)));
        }
        require(ok == !fechado[id], "aceitou repetido ou recusou novo");
        if (!ok) repetidos++;
        else if (!cancela) deveTerSaido += valor;
        fechado[id] = true;
    }
}

contract CofreInvariante is Base {
    AcasoNoCofre private acaso;

    function setUp() public {
        acaso = new AcasoNoCofre();
    }

    function targetContracts() public view returns (address[] memory alvos) {
        alvos = new address[](1);
        alvos[0] = address(acaso);
    }

    function invariant_CadaIdPagaNoMaximoUmaVez() public view {
        igual(acaso.ficha().balanceOf(address(0xA4A)), acaso.deveTerSaido(), "saiu diferente do devido");
    }
}
